package graph

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
)

// backfillComments keeps comments in memory, and answers the where filters that the backfill sends.
type backfillComments struct {
	commentpb.CommentsServiceClient

	mu    sync.Mutex
	rows  []*commentpb.Comment
	lists int
	// keeps is a post whose comments SetPostVisibility leaves as they are, as a service that never should
	keeps string
}

func (f *backfillComments) FindMany(_ context.Context, in *commonspb.Query, _ ...grpc.CallOption) (*commentpb.FindCommentsPayload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.lists++

	var where map[string]any
	if err := json.Unmarshal([]byte(in.GetWhere()), &where); err != nil || len(where) != 1 || !isNull(where, "postAuthor") {
		return nil, status.Error(codes.InvalidArgument, "unexpected where "+in.GetWhere())
	}

	response := &commentpb.FindCommentsPayload{}

	for _, row := range f.rows {
		if row.PostAuthor == nil && len(response.GetEdges()) < int(in.GetTake()) {
			response.Edges = append(response.Edges, &commentpb.CommentEdge{Node: row})
		}
	}

	return response, nil
}

// isNull is whether where has the field, as null.
func isNull(where map[string]any, field string) bool {
	value, ok := where[field]

	return ok && value == nil
}

func (f *backfillComments) SetPostVisibility(_ context.Context, in *commentpb.PostVisibility, _ ...grpc.CallOption) (*commonspb.Count, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, row := range f.rows {
		if row.GetPost() == in.GetPost() && in.GetPost() != f.keeps {
			row.PostDraft, row.PostAuthor = in.GetDraft(), ptr(in.GetAuthor())
		}
	}

	return &commonspb.Count{}, nil
}

func (f *backfillComments) DeleteMany(_ context.Context, in *commonspb.Query, _ ...grpc.CallOption) (*commonspb.Count, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var where map[string]string
	if err := json.Unmarshal([]byte(in.GetWhere()), &where); err != nil || len(where) != 1 || where["post"] == "" {
		return nil, status.Error(codes.InvalidArgument, "unexpected where "+in.GetWhere())
	}

	before := len(f.rows)
	f.rows = slices.DeleteFunc(f.rows, func(row *commentpb.Comment) bool { return row.GetPost() == where["post"] })

	return &commonspb.Count{Count: int32(before - len(f.rows))}, nil
}

// backfillPosts answers FindUnique from a map, NOT_FOUND for any other id, and fails the first fails calls.
type backfillPosts struct {
	postpb.PostsServiceClient

	mu    sync.Mutex
	posts map[string]*postpb.Post
	fails int
	gets  int
}

func (f *backfillPosts) FindUnique(_ context.Context, in *commonspb.Id, _ ...grpc.CallOption) (*postpb.Post, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.gets++

	if f.fails > 0 {
		f.fails--

		return nil, status.Error(codes.Unavailable, "unavailable")
	}

	post, ok := f.posts[in.GetId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}

	return post, nil
}

func newBackfillResolver(t *testing.T, posts map[string]*postpb.Post, rows ...*commentpb.Comment) (*Resolver, *backfillComments, *backfillPosts) {
	t.Helper()

	comments := &backfillComments{rows: rows}
	postsClient := &backfillPosts{posts: posts}

	return &Resolver{Clients: &clients.Clients{Comments: comments, Posts: postsClient}, Logger: slog.New(slog.DiscardHandler)}, comments, postsClient
}

func TestBackfillCommentVisibilityBringsOlderCommentsInLineWithTheirPosts(t *testing.T) {
	g, comments, _ := newBackfillResolver(t,
		map[string]*postpb.Post{"draft": {Id: "draft", Author: ptr("alice")}, "published": {Id: "published", Author: ptr("bob"), Published: ptr(true)}},
		&commentpb.Comment{Id: "c1", Post: ptr("draft")},
		&commentpb.Comment{Id: "c2", Post: ptr("draft")},
		&commentpb.Comment{Id: "c3", Post: ptr("published")},
		&commentpb.Comment{Id: "c4", Post: ptr("gone")},
		&commentpb.Comment{Id: "c5", Post: ptr("published"), PostAuthor: ptr("bob")},
	)

	posts, err := g.BackfillCommentVisibility(t.Context())
	if err != nil || posts != 3 {
		t.Fatalf("BackfillCommentVisibility = %d, %v; want 3 posts", posts, err)
	}

	type visibility struct {
		ID, Author string
		Draft      bool
	}

	got := []visibility{}
	for _, row := range comments.rows {
		got = append(got, visibility{row.GetId(), row.GetPostAuthor(), row.GetPostDraft()})
	}

	want := []visibility{{"c1", "alice", true}, {"c2", "alice", true}, {"c3", "bob", false}, {"c5", "bob", false}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("comments = %v, want %v", got, want)
	}
}

func TestBackfillCommentVisibilityIsOneQueryOnceEveryCommentHasItsPostAuthor(t *testing.T) {
	g, comments, posts := newBackfillResolver(t, nil, &commentpb.Comment{Id: "c1", Post: ptr("p1"), PostAuthor: ptr("bob")})

	count, err := g.BackfillCommentVisibility(t.Context())
	if err != nil || count != 0 {
		t.Fatalf("BackfillCommentVisibility = %d, %v; want nothing done", count, err)
	}

	if comments.lists != 1 || posts.gets != 0 {
		t.Errorf("%d comment lists and %d post reads, want one list only", comments.lists, posts.gets)
	}
}

func TestBackfillCommentVisibilityGoesThroughEveryPageAndStopsOnCommentsLeftWithoutAuthor(t *testing.T) {
	published := map[string]*postpb.Post{}
	rows := []*commentpb.Comment{}

	for i := range backfillPageSize + 5 {
		id := "p" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		published[id] = &postpb.Post{Id: id, Author: ptr("alice"), Published: ptr(true)}
		rows = append(rows, &commentpb.Comment{Id: "c" + id, Post: ptr(id)})
	}

	g, comments, _ := newBackfillResolver(t, published, rows...)
	comments.keeps = rows[0].GetPost()

	count, err := g.BackfillCommentVisibility(t.Context())
	if err != nil || count != backfillPageSize+5 {
		t.Fatalf("BackfillCommentVisibility = %d, %v; want %d posts", count, err, backfillPageSize+5)
	}

	if comments.lists != 3 {
		t.Errorf("%d comment lists, want 3", comments.lists)
	}

	left := []string{}
	for _, row := range comments.rows {
		if row.PostAuthor == nil {
			left = append(left, row.GetId())
		}
	}

	if want := []string{rows[0].GetId()}; !reflect.DeepEqual(left, want) {
		t.Errorf("left without a post author: %v, want %v", left, want)
	}
}

func TestRunCommentVisibilityBackfillTriesAgainUntilItIsDone(t *testing.T) {
	retry := BackfillRetry
	BackfillRetry = time.Millisecond
	t.Cleanup(func() { BackfillRetry = retry })

	g, comments, posts := newBackfillResolver(t, map[string]*postpb.Post{"p1": {Id: "p1", Author: ptr("alice"), Published: ptr(true)}}, &commentpb.Comment{Id: "c1", Post: ptr("p1")})
	posts.fails = 2

	g.RunCommentVisibilityBackfill(t.Context())

	if posts.gets != 3 || comments.rows[0].GetPostAuthor() != "alice" {
		t.Errorf("%d post reads, post author %q; want 3 and alice", posts.gets, comments.rows[0].GetPostAuthor())
	}
}

func TestRunCommentVisibilityBackfillStopsWithItsContext(t *testing.T) {
	g, _, posts := newBackfillResolver(t, nil, &commentpb.Comment{Id: "c1", Post: ptr("p1")})
	posts.fails = 1_000

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		g.RunCommentVisibilityBackfill(ctx)
		close(done)
	}()

	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		posts.mu.Lock()
		gets := posts.gets
		posts.mu.Unlock()

		if gets > 0 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("the backfill did not start")
		}
	}

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("the backfill did not stop with its context")
	}
}
