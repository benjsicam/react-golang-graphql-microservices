package graph

import (
	"context"
	"log/slog"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/pubsub"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

// updatePost is UpdatePost for a signed-in user. Its comments are hidden before the post becomes a draft, and shown
// again after it is published.
func (r *Resolver) updatePost(ctx context.Context, user *model.User, data model.UpdatePostInput, id string) (*model.PostPayload, error) {
	if err := checkAll(checkLength("title", data.Title, MaxTitleLength, 1), checkLength("body", data.Body, MaxBodyLength, 0)); err != nil {
		return nil, err
	}

	// The comments of a post that becomes a draft are hidden before it changes, and only when the caller is its
	// author: if that fails, the post stays published, with its comments (shown again if some were hidden by then)
	unpublishing, wasPublished := false, false

	if data.Published != nil && !*data.Published {
		current, err := r.Clients.Posts.FindUnique(ctx, &commonspb.Id{Id: id})
		if err != nil {
			return nil, err
		}

		if current.GetAuthor() == user.ID {
			unpublishing, wasPublished = true, current.GetPublished()

			if err := r.setCommentsVisibility(ctx, id, true, user.ID); err != nil {
				if wasPublished {
					r.showCommentsAgain(ctx, id, user.ID)
				}

				return nil, err
			}
		}
	}

	// A draft that this update publishes is announced then, as createPost announces a post created published
	wasDraft := false

	if data.Published != nil && *data.Published {
		count, err := r.Clients.Posts.Count(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"id": id, "published": false})})
		if err != nil {
			return nil, err
		}

		wasDraft = count.GetCount() > 0
	}

	updated, err := r.Clients.Posts.Update(clients.AsUser(ctx, user.ID), &postpb.UpdatePostInput{Id: id, Data: &postpb.Post{Title: data.Title, Body: data.Body, Published: data.Published}})
	if err != nil {
		// The post did not change: its comments, hidden for it, are shown again
		if wasPublished {
			r.showCommentsAgain(ctx, id, user.ID)
		}

		return nil, err
	}

	post := model.PostFrom(updated)

	// Hidden again once the post is a draft: a comment created meanwhile, by someone who found the post published, is
	// hidden too (createComment checks the post once more after it creates one). A failure is answered as one, so that
	// the client retries: the update is idempotent
	if unpublishing && !post.Published {
		if err := r.setCommentsVisibility(ctx, id, true, user.ID); err != nil {
			return nil, err
		}
	}

	// Announced first, even when the client has gone: a retry after a failure below finds the post published already,
	// and would not announce it. The post is saved by then, so a failure to announce it is logged
	if wasDraft && post.Published {
		if err := r.PubSub.Publish(context.WithoutCancel(ctx), pubsub.PostAdded, post); err != nil {
			r.Logger.ErrorContext(ctx, "Failed to announce a published post", logging.Err(err), slog.String("postId", id))
		}
	}

	// Shown again once it is published. A failure is answered as one, so that the client retries: the update is
	// idempotent
	if data.Published != nil && *data.Published && post.Published {
		if err := r.setCommentsVisibility(ctx, id, false, post.Author); err != nil {
			return nil, err
		}
	}

	return &model.PostPayload{Post: post}, nil
}

// showCommentsAgain shows again the comments of a post that stays published, even when the client has gone (logged if
// that fails).
func (r *Resolver) showCommentsAgain(ctx context.Context, post, author string) {
	if err := r.setCommentsVisibility(context.WithoutCancel(ctx), post, false, author); err != nil {
		r.Logger.ErrorContext(ctx, "Failed to show again the comments of a post that stayed published", logging.Err(err), slog.String("postId", post))
	}
}

// deletePost is DeletePost for a signed-in user: the post, then its comments.
func (r *Resolver) deletePost(ctx context.Context, user *model.User, id string) (*model.DeletePostPayload, error) {
	count, err := r.Clients.Posts.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"id": id, "author": user.ID})})
	if err != nil {
		return nil, err
	}

	// Its comments go with it, even when the client has gone. The post is gone by then: a failure here is logged, not
	// answered as one that the client would retry, finding no post
	if count.GetCount() > 0 {
		where := querybuild.Encode(map[string]any{"post": id})
		if _, err := r.Clients.Comments.DeleteMany(context.WithoutCancel(ctx), &commonspb.Query{Where: where}); err != nil {
			r.Logger.ErrorContext(ctx, "Failed to delete the comments of a deleted post", logging.Err(err), slog.String("postId", id))
		}
	}

	return &model.DeletePostPayload{Count: ptr(int(count.GetCount()))}, nil
}
