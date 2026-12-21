package graph

import (
	"context"
	"log/slog"
	"slices"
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
	// The posts of every attempt: those of an attempt that failed are done, and not looked at again
	total := 0

	for {
		posts, err := r.BackfillCommentVisibility(ctx)
		total += posts

		if err == nil {
			if total > 0 {
				r.Logger.InfoContext(ctx, "Brought older comments in line with their posts", slog.Int("posts", total))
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
//
// It goes through those comments by id, each page after the last id of the one before: a cursor would not do, as the
// comments of a page leave the filter once they are brought in line (a cursor whose record is gone gives an empty
// page), and reading the first page again would never get past comments that stay without their post author.
func (r *Resolver) BackfillCommentVisibility(ctx context.Context) (int, error) {
	done := map[string]bool{}
	last := ""

	for {
		where := map[string]any{"postAuthor": nil}
		if last != "" {
			where["id"] = map[string]any{"gt": last}
		}

		page, err := r.Clients.Comments.FindMany(ctx, &commonspb.Query{
			Where: querybuild.Encode(where), OrderBy: `[{"id":"asc"}]`, Select: []string{"id", "post"}, Take: backfillPageSize,
		})
		if err != nil {
			return len(done), err
		}

		edges := page.GetEdges()
		posts := []string{}

		for _, edge := range edges {
			// A comment on no post (the column allows it, though the gateway never writes one) has no post to follow
			if post := edge.GetNode().GetPost(); post != "" && !slices.Contains(posts, post) {
				posts = append(posts, post)
			}
		}

		for _, post := range posts {
			if err := r.bringCommentsInLine(ctx, post); err != nil {
				return len(done), err
			}

			done[post] = true
		}

		if len(edges) < backfillPageSize {
			return len(done), nil
		}

		last = edges[len(edges)-1].GetNode().GetId()
	}
}

// commentVisibility is what the comments keep of their post.
type commentVisibility struct {
	draft  bool
	author string
}

// bringCommentsInLine records on every comment of a post whether it is a draft and who wrote it, or deletes them if the
// post is gone. It reads the post again after each write, and writes again until what it wrote is what the post still
// is: a publish or unpublish between its read and its write would otherwise be undone by the write, the comments of a
// draft shown to everyone. Each one writes the comments' visibility after changing the post, so that a write of the
// backfill that comes later reads the post as it is.
func (r *Resolver) bringCommentsInLine(ctx context.Context, id string) error {
	var written *commentVisibility

	for {
		found, err := r.Clients.Posts.FindUnique(ctx, &commonspb.Id{Id: id})
		if gqlerr.IsNotFound(err) {
			// Left by a post deleted before deleting a post took its comments with it
			_, err = r.Clients.Comments.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"post": id})})

			return err
		}

		if err != nil {
			return err
		}

		visibility := commentVisibility{draft: !found.GetPublished(), author: found.GetAuthor()}
		if written != nil && *written == visibility {
			return nil
		}

		if err := r.setCommentsVisibility(ctx, id, visibility.draft, visibility.author); err != nil {
			return err
		}

		written = &visibility
	}
}
