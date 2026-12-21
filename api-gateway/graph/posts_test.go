package graph

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/pubsub"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
)

// calls records, in order, what the fakes below were asked to do.
type calls []string

func (c *calls) add(format string, args ...any) { *c = append(*c, fmt.Sprintf(format, args...)) }

type fakePosts struct {
	postpb.PostsServiceClient

	calls     *calls
	current   *postpb.Post
	findErr   error
	drafts    int32
	updated   *postpb.Post
	updateErr error
	// deleted runs once a post is deleted, as when the client goes away then
	deleted func()
}

func (f *fakePosts) DeleteMany(context.Context, *commonspb.Query, ...grpc.CallOption) (*commonspb.Count, error) {
	if f.deleted != nil {
		f.deleted()
	}

	return &commonspb.Count{Count: 1}, nil
}

func (f *fakePosts) FindUnique(context.Context, *commonspb.Id, ...grpc.CallOption) (*postpb.Post, error) {
	return f.current, f.findErr
}

func (f *fakePosts) Count(context.Context, *commonspb.Query, ...grpc.CallOption) (*commonspb.Count, error) {
	return &commonspb.Count{Count: f.drafts}, nil
}

func (f *fakePosts) Update(context.Context, *postpb.UpdatePostInput, ...grpc.CallOption) (*postpb.Post, error) {
	f.calls.add("update")

	return f.updated, f.updateErr
}

type fakeComments struct {
	commentpb.CommentsServiceClient

	calls         *calls
	visibilityErr error
}

func (f *fakeComments) SetPostVisibility(_ context.Context, in *commentpb.PostVisibility, _ ...grpc.CallOption) (*commonspb.Count, error) {
	f.calls.add("setPostVisibility draft=%t", in.GetDraft())

	return &commonspb.Count{}, f.visibilityErr
}

func (f *fakeComments) DeleteMany(ctx context.Context, in *commonspb.Query, _ ...grpc.CallOption) (*commonspb.Count, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}

	f.calls.add("deleteMany %s", in.GetWhere())

	return &commonspb.Count{Count: 1}, nil
}

// publishHook answers Redis's PUBLISH without a server, and records it.
type publishHook struct {
	calls *calls
	err   error
}

func (h publishHook) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h publishHook) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		h.calls.add("%s", cmd.Name())

		return h.err
	}
}

func (h publishHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

type fixture struct {
	resolver *Resolver
	posts    *fakePosts
	comments *fakeComments
	hook     *publishHook
	calls    *calls
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	recorded := &calls{}
	hook := &publishHook{calls: recorded}
	client := redis.NewClient(&redis.Options{Addr: "localhost:0"})
	client.AddHook(hook)
	t.Cleanup(func() { _ = client.Close() })

	posts := &fakePosts{calls: recorded}
	comments := &fakeComments{calls: recorded}
	logger := slog.New(slog.DiscardHandler)

	return &fixture{
		resolver: &Resolver{
			Clients: &clients.Clients{Posts: posts, Comments: comments},
			PubSub:  pubsub.New(client, logger),
			Logger:  logger,
		},
		posts:    posts,
		comments: comments,
		hook:     hook,
		calls:    recorded,
	}
}

func post(published bool) *postpb.Post {
	return &postpb.Post{Id: "p1", Author: ptr("u1"), Published: &published, Title: ptr("Title")}
}

var author = &model.User{ID: "u1"}

var errUnavailable = status.Error(codes.Unavailable, "unavailable")

func TestUpdatePostShowsTheCommentsAgainWhenUnpublishingFails(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(true)
	f.posts.updateErr = errUnavailable

	_, err := f.resolver.updatePost(t.Context(), author, model.UpdatePostInput{Published: ptr(false)}, "p1")

	if !errors.Is(err, errUnavailable) {
		t.Fatalf("updatePost error = %v, want %v", err, errUnavailable)
	}

	want := calls{"setPostVisibility draft=true", "update", "setPostVisibility draft=false"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func TestUpdatePostLeavesTheCommentsOfADraftHiddenWhenTheUpdateFails(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(false)
	f.posts.updateErr = errUnavailable

	if _, err := f.resolver.updatePost(t.Context(), author, model.UpdatePostInput{Published: ptr(false)}, "p1"); err == nil {
		t.Fatal("updatePost succeeded, want its error")
	}

	want := calls{"setPostVisibility draft=true", "update"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func TestUpdatePostAnnouncesAPublishedDraftBeforeShowingItsComments(t *testing.T) {
	f := newFixture(t)
	f.posts.drafts = 1
	f.posts.updated = post(true)
	f.comments.visibilityErr = errUnavailable

	_, err := f.resolver.updatePost(t.Context(), author, model.UpdatePostInput{Published: ptr(true)}, "p1")

	// The client retries on the error, and the post, published by then, would not be announced on the retry
	if !errors.Is(err, errUnavailable) {
		t.Fatalf("updatePost error = %v, want %v", err, errUnavailable)
	}

	want := calls{"update", "publish", "setPostVisibility draft=false"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func TestUpdatePostAnswersThePostWhenItsAnnouncementFails(t *testing.T) {
	f := newFixture(t)
	f.posts.drafts = 1
	f.posts.updated = post(true)
	f.hook.err = errors.New("redis down")

	payload, err := f.resolver.updatePost(t.Context(), author, model.UpdatePostInput{Published: ptr(true)}, "p1")
	if err != nil {
		t.Fatalf("updatePost error = %v, want none", err)
	}

	if !payload.Post.Published {
		t.Fatal("updatePost answered a draft, want the published post")
	}

	want := calls{"update", "publish", "setPostVisibility draft=false"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func comment() *model.Comment {
	return &model.Comment{ID: "c1", Post: "p1", Author: "u2"}
}

func TestRecheckCommentVisibilityTakesTheCommentBackWhenHidingFails(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(false)
	f.comments.visibilityErr = errUnavailable
	created := comment()

	err := f.resolver.recheckCommentVisibility(t.Context(), created)

	if !errors.Is(err, errUnavailable) {
		t.Fatalf("recheckCommentVisibility error = %v, want %v", err, errUnavailable)
	}

	want := calls{"setPostVisibility draft=true", "deleteMany " + querybuild.Encode(map[string]any{"id": "c1"})}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func TestRecheckCommentVisibilityHidesTheCommentsOfADraft(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(false)
	created := comment()

	if err := f.resolver.recheckCommentVisibility(t.Context(), created); err != nil {
		t.Fatalf("recheckCommentVisibility error = %v, want none", err)
	}

	want := calls{"setPostVisibility draft=true"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}

	if !created.PostDraft {
		t.Fatal("the comment of a draft is not marked as one")
	}
}

func TestRecheckCommentVisibilityLeavesTheCommentsOfAPublishedPost(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(true)
	created := comment()

	if err := f.resolver.recheckCommentVisibility(t.Context(), created); err != nil {
		t.Fatalf("recheckCommentVisibility error = %v, want none", err)
	}

	if len(*f.calls) > 0 {
		t.Fatalf("calls = %q, want none", *f.calls)
	}
}

func TestRecheckCommentVisibilityTakesTheCommentBackWhenThePostCannotBeRead(t *testing.T) {
	for name, c := range map[string]struct {
		findErr error
		want    string
	}{
		"deleted":    {status.Error(codes.NotFound, "Record not found."), gqlerr.PostNotFound},
		"unreadable": {errUnavailable, errUnavailable.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.posts.findErr = c.findErr

			err := f.resolver.recheckCommentVisibility(t.Context(), comment())
			if err == nil || err.Error() != c.want {
				t.Fatalf("recheckCommentVisibility error = %v, want %q", err, c.want)
			}

			want := calls{"deleteMany " + querybuild.Encode(map[string]any{"id": "c1"})}
			if !slices.Equal(*f.calls, want) {
				t.Fatalf("calls = %q, want %q", *f.calls, want)
			}
		})
	}
}

func TestRecheckCommentVisibilityShowsTheCommentsOfADraftPublishedMeanwhile(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(true)
	created := comment()
	created.PostDraft = true

	if err := f.resolver.recheckCommentVisibility(t.Context(), created); err != nil {
		t.Fatalf("recheckCommentVisibility error = %v, want none", err)
	}

	want := calls{"setPostVisibility draft=false"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}

	if created.PostDraft {
		t.Fatal("the comment of a published post is still marked as a draft's")
	}
}

func TestUpdatePostShowsTheCommentsAgainWhenHidingThemFails(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(true)
	f.comments.visibilityErr = errUnavailable

	if _, err := f.resolver.updatePost(t.Context(), author, model.UpdatePostInput{Published: ptr(false)}, "p1"); !errors.Is(err, errUnavailable) {
		t.Fatalf("updatePost error = %v, want %v", err, errUnavailable)
	}

	want := calls{"setPostVisibility draft=true", "setPostVisibility draft=false"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func TestUpdatePostHidesTheCommentsAgainOnceThePostIsADraft(t *testing.T) {
	f := newFixture(t)
	f.posts.current = post(true)
	f.posts.updated = post(false)

	if _, err := f.resolver.updatePost(t.Context(), author, model.UpdatePostInput{Published: ptr(false)}, "p1"); err != nil {
		t.Fatalf("updatePost error = %v, want none", err)
	}

	// Again after the change: a comment created meanwhile, by someone who found the post published, is hidden too
	want := calls{"setPostVisibility draft=true", "update", "setPostVisibility draft=true"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}

func TestDeletePostDeletesItsCommentsEvenWhenTheClientHasGone(t *testing.T) {
	f := newFixture(t)
	ctx, leave := context.WithCancel(t.Context())
	f.posts.deleted = leave

	if _, err := f.resolver.deletePost(ctx, author, "p1"); err != nil {
		t.Fatalf("deletePost error = %v, want none", err)
	}

	want := calls{"deleteMany " + querybuild.Encode(map[string]any{"post": "p1"})}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("calls = %q, want %q", *f.calls, want)
	}
}
