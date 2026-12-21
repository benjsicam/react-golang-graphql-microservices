package graph

import (
	"context"
	"log/slog"
	"time"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

// backfillPageSize is how many comments are looked at in each round of BackfillCommentVisibility.
const backfillPageSize = 100

// BackfillRetry is how long RunCommentVisibilityBackfill waits before trying again when a service does not answer, as
// while the stack starts.
var BackfillRetry = 30 * time.Second

// RunCommentVisibilityBackfill runs BackfillCommentVisibility, and again later if a service fails, until it is done or
// ctx ends. It is meant to run in the background each time the gateway starts.
func (r *Resolver) RunCommentVisibilityBackfill(ctx context.Context) {
	for {
		posts, err := r.BackfillCommentVisibility(ctx)
		if err == nil {
			if posts > 0 {
				r.Logger.InfoContext(ctx, "Brought older comments in line with their posts", slog.Int("posts", posts))
			}

			return
		}

		if ctx.Err() != nil {
			return
		}

		r.Logger.WarnContext(ctx, "Failed to bring older comments in line with their posts; trying again later", logging.Err(err))

		select {
		case <-ctx.Done():
			return
		case <-time.After(BackfillRetry):
		}
	}
}

// BackfillCommentVisibility brings the comments written before comments carried their post's visibility (the
// migration 20261216000000_post_visibility of comments-svc) in line with their posts, and returns how many posts it took.
// Until then each counts as on a published post, so that the comments of a draft would show to everyone, and deleting
// the post's author would leave them behind. The migration cannot do it, as posts and comments live in separate
// databases. Such a comment has no postAuthor: every comment since gets its post's. After the first time it finds
// nothing to do in one query; every replica may run it at once, as each step can run again.
func (r *Resolver) BackfillCommentVisibility(ctx context.Context) (int, error) {
	done := map[string]bool{}

	for {
		page, err := r.Clients.Comments.FindMany(ctx, &commonspb.Query{
			Where: querybuild.Encode(map[string]any{"postAuthor": nil}), Select: []string{"id", "post"}, Take: backfillPageSize,
		})
		if err != nil {
			return len(done), err
		}

		posts := []string{}

		for _, edge := range page.GetEdges() {
			if post := edge.GetNode().GetPost(); !done[post] {
				done[post] = true
				posts = append(posts, post)
			}
		}

		if len(posts) == 0 {
			// Comments that a post done already did not take: never expected, and looked at again at the next start
			if len(page.GetEdges()) > 0 {
				ids := make([]string, len(page.GetEdges()))
				for i, edge := range page.GetEdges() {
					ids[i] = edge.GetNode().GetId()
				}

				r.Logger.WarnContext(ctx, "Comments stay without their post author", slog.Any("comments", ids))
			}

			return len(done), nil
		}

		for _, post := range posts {
			if err := r.bringCommentsInLine(ctx, post); err != nil {
				return len(done), err
			}
		}
	}
}

// bringCommentsInLine records on every comment of a post whether it is a draft and who wrote it, or deletes them if the
// post is gone.
func (r *Resolver) bringCommentsInLine(ctx context.Context, id string) error {
	found, err := r.Clients.Posts.FindUnique(ctx, &commonspb.Id{Id: id})
	if gqlerr.IsNotFound(err) {
		// Left by a post deleted before deleting a post took its comments with it
		_, err = r.Clients.Comments.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"post": id})})

		return err
	}

	if err != nil {
		return err
	}

	return r.setCommentsVisibility(ctx, id, !found.GetPublished(), found.GetAuthor())
}
