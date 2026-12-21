package graph

import (
	"context"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/loaders"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/pubsub"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

// Comments is a page of the comments the viewer may see: those of published posts, and those of their own drafts.
func (r *queryResolver) Comments(ctx context.Context, after *string, before *string, first *int, last *int, orderBy []map[string]any, q *string, where map[string]any) (*model.CommentsConnection, error) {
	visible, err := r.visibleComments(ctx)
	if err != nil {
		return nil, err
	}

	query, err := querybuild.FindMany([]map[string]any{visible, querybuild.Search("text", q), where}, orderBy, querybuild.Connection{First: first, Last: last, Before: before, After: after})
	if err != nil {
		return nil, err
	}

	page, err := r.Clients.Comments.FindMany(ctx, query)
	if err != nil {
		return nil, err
	}

	return model.CommentsConnectionFrom(page), nil
}

// CommentCount is how many of the comments the viewer may see match.
func (r *queryResolver) CommentCount(ctx context.Context, q *string, where map[string]any) (int, error) {
	visible, err := r.visibleComments(ctx)
	if err != nil {
		return 0, err
	}

	count, err := r.Clients.Comments.Count(ctx, &commonspb.Query{Where: querybuild.Where(visible, querybuild.Search("text", q), where)})
	if err != nil {
		return 0, err
	}

	return int(count.GetCount()), nil
}

// CreateComment comments on a post the user may see ("Post not found." for another user's draft, or no post), and
// announces the comment to commentAdded.
func (r *mutationResolver) CreateComment(ctx context.Context, data model.CreateCommentInput) (*model.CommentPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	if err := checkLength("text", &data.Text, MaxCommentLength, 1); err != nil {
		return nil, err
	}

	// Only on a post the user can see: another user's draft is refused as if there were no post
	post, err := r.postByID(ctx, data.Post)
	if gqlerr.IsNotFound(err) {
		return nil, gqlerr.UserInput(gqlerr.PostNotFound)
	}

	if err != nil {
		return nil, err
	}

	draft := !post.Published

	created, err := r.Clients.Comments.Create(ctx, &commentpb.CreateCommentInput{Text: &data.Text, Post: &data.Post, Author: &user.ID, PostDraft: &draft, PostAuthor: &post.Author})
	if err != nil {
		return nil, err
	}

	comment := model.CommentFrom(created)

	// The post may have been unpublished, or published, meanwhile: its comments were hidden or shown before this one
	// existed
	if err := r.recheckCommentVisibility(ctx, comment); err != nil {
		return nil, err
	}

	// The comment is saved by then: a failure to announce it is logged, so that a retry does not post it twice
	if err := r.PubSub.Publish(ctx, pubsub.CommentAdded, comment); err != nil {
		r.Logger.ErrorContext(ctx, "Failed to announce a new comment", logging.Err(err))
	}

	return &model.CommentPayload{Comment: comment}, nil
}

// UpdateComment changes one of the signed-in user's comments (comments-svc refuses another user's).
func (r *mutationResolver) UpdateComment(ctx context.Context, data model.UpdateCommentInput, id string) (*model.CommentPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	if err := checkLength("text", data.Text, MaxCommentLength, 1); err != nil {
		return nil, err
	}

	updated, err := r.Clients.Comments.Update(clients.AsUser(ctx, user.ID), &commentpb.UpdateCommentInput{Id: id, Data: &commentpb.Comment{Text: data.Text}})
	if err != nil {
		return nil, err
	}

	return &model.CommentPayload{Comment: model.CommentFrom(updated)}, nil
}

// DeleteComment deletes one of the signed-in user's comments.
func (r *mutationResolver) DeleteComment(ctx context.Context, id string) (*model.DeleteCommentPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	count, err := r.Clients.Comments.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"id": id, "author": user.ID})})
	if err != nil {
		return nil, err
	}

	return &model.DeleteCommentPayload{Count: ptr(int(count.GetCount()))}, nil
}

// CommentAdded announces the new comments on a post the viewer may see (NOT_FOUND for another user's draft).
func (r *subscriptionResolver) CommentAdded(ctx context.Context, post string) (<-chan *model.Comment, error) {
	found, err := r.Clients.Posts.FindUnique(ctx, &commonspb.Id{Id: post})
	if err != nil {
		return nil, err
	}

	user, err := r.Auth.OptionalUser(ctx)
	if err != nil {
		return nil, err
	}

	if !canSee(user, model.PostFrom(found)) {
		return nil, gqlerr.NotFound()
	}

	// Open to everyone once subscribed: a comment on a draft is its author's alone
	return pubsub.Subscribe(ctx, r.PubSub, pubsub.CommentAdded, func(comment *model.Comment) bool { return comment.Post == post && !comment.PostDraft })
}

// Author is the comment's author.
func (r *commentResolver) Author(ctx context.Context, obj *model.Comment) (*model.User, error) {
	return loaders.For(ctx).Users.Load(ctx, obj.Author)
}

// Post is the post the comment is on, if the viewer may see it (NOT_FOUND once it is unpublished, but to its author).
func (r *commentResolver) Post(ctx context.Context, obj *model.Comment) (*model.Post, error) {
	return r.postByID(ctx, obj.Post)
}
