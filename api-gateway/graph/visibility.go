package graph

import (
	"context"
	"log/slog"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/loaders"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

// Drafts are private: a visitor sees only published posts, and a signed-in user sees published posts and their own
// drafts. The rules are applied by the gateway to every way of reading posts (posts, postCount, post, a user's posts,
// a comment's post, commenting and subscribing to a post's comments), whatever filter the client sends.

// viewer is the signed-in user of the operation, or nil for a visitor.
func (r *Resolver) viewer(ctx context.Context) (*model.User, error) {
	return loaders.For(ctx).Viewer(ctx, r.Auth.OptionalUser)
}

// visiblePosts is the condition, ANDed with the client's where, that leaves out the posts the viewer may not see.
func (r *Resolver) visiblePosts(ctx context.Context) (map[string]any, error) {
	user, err := r.viewer(ctx)
	if err != nil {
		return nil, err
	}

	return visibleTo(user), nil
}

func visibleTo(user *model.User) map[string]any {
	if user == nil {
		return map[string]any{"published": true}
	}

	return map[string]any{"OR": []any{map[string]any{"published": true}, map[string]any{"author": user.ID}}}
}

// visibleComments is the condition, ANDed with the client's where, that leaves out the comments the viewer may not
// see: those of another user's draft.
func (r *Resolver) visibleComments(ctx context.Context) (map[string]any, error) {
	user, err := r.viewer(ctx)
	if err != nil {
		return nil, err
	}

	return commentsVisibleTo(user), nil
}

func commentsVisibleTo(user *model.User) map[string]any {
	if user == nil {
		return map[string]any{"postDraft": false}
	}

	return map[string]any{"OR": []any{map[string]any{"postDraft": false}, map[string]any{"postAuthor": user.ID}}}
}

// canSee tells whether the viewer may see a post: it is published, or it is theirs.
func canSee(user *model.User, post *model.Post) bool {
	return post.Published || (user != nil && user.ID == post.Author)
}

// visiblePost is the post, or NOT_FOUND if it does not exist or the viewer may not see it (a draft looks like no
// post at all, so that its existence is not given away).
func (r *Resolver) visiblePost(ctx context.Context, post *model.Post, err error) (*model.Post, error) {
	if err != nil {
		return nil, err
	}

	user, err := r.viewer(ctx)
	if err != nil {
		return nil, err
	}

	if !canSee(user, post) {
		return nil, gqlerr.NotFound()
	}

	return post, nil
}

// postByID is a post the viewer may see, by id, through the operation's loader.
func (r *Resolver) postByID(ctx context.Context, id string) (*model.Post, error) {
	post, err := loaders.For(ctx).Posts.Load(ctx, id)

	return r.visiblePost(ctx, post, err)
}

// recheckCommentVisibility brings a new comment in line with its post, which may have changed between createComment's
// look at it and the comment's creation: a post unpublished meanwhile hid its comments before this one existed, and a
// draft published meanwhile showed them. A comment whose post can no longer be read (deleted, or posts-svc failing) is
// taken back, and so is one that cannot be hidden on a draft, and an error is returned, for the client to retry.
func (r *Resolver) recheckCommentVisibility(ctx context.Context, comment *model.Comment) error {
	found, err := r.Clients.Posts.FindUnique(ctx, &commonspb.Id{Id: comment.Post})
	if err != nil {
		r.takeBack(ctx, comment)

		if gqlerr.IsNotFound(err) {
			return gqlerr.UserInput(gqlerr.PostNotFound)
		}

		return err
	}

	draft := !found.GetPublished()
	if comment.PostDraft == draft {
		return nil
	}

	if err := r.setCommentsVisibility(ctx, comment.Post, draft, found.GetAuthor()); err != nil {
		// Left hidden on a post published meanwhile, the comment is its post author's alone until the post changes
		// again: logged. Left visible on a draft, it would show the draft to others.
		if !draft {
			r.Logger.ErrorContext(ctx, "Failed to show a new comment on a post published meanwhile", logging.Err(err), slog.String("commentId", comment.ID))

			return nil
		}

		r.takeBack(ctx, comment)

		return err
	}

	comment.PostDraft = draft

	return nil
}

// takeBack deletes a new comment that must not stay, even when the client has gone (logged if that fails too).
func (r *Resolver) takeBack(ctx context.Context, comment *model.Comment) {
	where := querybuild.Encode(map[string]any{"id": comment.ID})
	if _, err := r.Clients.Comments.DeleteMany(context.WithoutCancel(ctx), &commonspb.Query{Where: where}); err != nil {
		r.Logger.ErrorContext(ctx, "Failed to take back a new comment", logging.Err(err), slog.String("commentId", comment.ID))
	}
}

// setCommentsVisibility records, on every comment of a post, whether it is a draft and who wrote it.
func (r *Resolver) setCommentsVisibility(ctx context.Context, post string, draft bool, author string) error {
	_, err := r.Clients.Comments.SetPostVisibility(ctx, &commentpb.PostVisibility{Post: post, Draft: draft, Author: author})

	return err
}
