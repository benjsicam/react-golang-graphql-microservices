package graph

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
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
	// rejects is a post whose comments SetPostVisibility refuses to write
	rejects string
}

func (f *backfillComments) FindMany(_ context.Context, in *commonspb.Query, _ ...grpc.CallOption) (*commentpb.FindCommentsPayload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.lists++

	var where struct {
		ID struct {
			Gt string `json:"gt"`
		} `json:"id"`
	}

	var fields map[string]any
	if json.Unmarshal([]byte(in.GetWhere()), &fields) != nil || json.Unmarshal([]byte(in.GetWhere()), &where) != nil ||
		!isNull(fields, "postAuthor") || len(fields) > 2 || !slices.Contains([]string{"", `[{"id":"asc"}]`}, in.GetOrderBy()) {
		return nil, status.Error(codes.InvalidArgument, "unexpected query "+in.GetWhere()+" "+in.GetOrderBy())
	}

	rows := slices.SortedFunc(slices.Values(f.rows), func(a, b *commentpb.Comment) int { return strings.Compare(a.GetId(), b.GetId()) })
	response := &commentpb.FindCommentsPayload{}

	for _, row := range rows {
		if row.PostAuthor == nil && row.GetId() > where.ID.Gt && len(response.GetEdges()) < int(in.GetTake()) {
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

	// The service refuses an empty author too
	if in.GetPost() == f.rejects || in.GetAuthor() == "" {
		return nil, status.Error(codes.InvalidArgument, "rejected")
	}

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
	// failing is the post whose reads fail, every post's when empty
	failing string
	gets    int
	// changed runs after the first read of a post, as a publish or unpublish that runs while the backfill has read it
	changed func(id string)
	read    map[string]bool
}

func (f *backfillPosts) FindUnique(_ context.Context, in *commonspb.Id, _ ...grpc.CallOption) (*postpb.Post, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.gets++

	if f.fails > 0 && (f.failing == "" || f.failing == in.GetId()) {
		f.fails--

		return nil, status.Error(codes.Unavailable, "unavailable")
	}

	post, ok := f.posts[in.GetId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}

	response := &postpb.Post{Id: post.GetId(), Author: ptr(post.GetAuthor()), Published: ptr(post.GetPublished())}

	if f.changed != nil && !f.read[in.GetId()] {
		f.read = map[string]bool{in.GetId(): true}
		f.changed(in.GetId())
	}

	return response, nil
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
		&commentpb.Comment{Id: "c6"},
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

	want := []visibility{{"c1", "alice", true}, {"c2", "alice", true}, {"c3", "bob", false}, {"c5", "bob", false}, {"c6", "", false}}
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

func TestBackfillCommentVisibilityGoesThroughEveryPagePastCommentsLeftWithoutAuthor(t *testing.T) {
	posts := map[string]*postpb.Post{}
	rows := []*commentpb.Comment{}

	// A first page of comments that stay without their post author, then the comments of other posts
	for i := range backfillPageSize {
		rows = append(rows, &commentpb.Comment{Id: fmt.Sprintf("c0-%03d", i), Post: ptr("p0")})
	}

	for i := range 5 {
		id := fmt.Sprintf("p%d", i+1)
		rows = append(rows, &commentpb.Comment{Id: "c" + id, Post: ptr(id)})
	}

	for _, row := range rows {
		posts[row.GetPost()] = &postpb.Post{Id: row.GetPost(), Author: ptr("alice"), Published: ptr(true)}
	}

	g, comments, _ := newBackfillResolver(t, posts, rows...)
	comments.keeps = "p0"

	count, err := g.BackfillCommentVisibility(t.Context())
	if err != nil || count != 6 {
		t.Fatalf("BackfillCommentVisibility = %d, %v; want 6 posts", count, err)
	}

	if comments.lists != 2 {
		t.Errorf("%d comment lists, want 2", comments.lists)
	}

	left := 0
	for _, row := range comments.rows {
		if row.PostAuthor == nil {
			if row.GetPost() != "p0" {
				t.Errorf("comment %s left without a post author", row.GetId())
			}

			left++
		}
	}

	if left != backfillPageSize {
		t.Errorf("%d comments left without a post author, want %d", left, backfillPageSize)
	}
}

// A publish or unpublish that runs between the backfill's read of the post and its write changes the post, then the
// visibility of its comments: the backfill's write, which comes after, must not leave them as the post was before.
func TestBackfillCommentVisibilityWritesAgainWhenThePostChangesMeanwhile(t *testing.T) {
	for _, published := range []bool{true, false} {
		g, comments, posts := newBackfillResolver(t,
			map[string]*postpb.Post{"p1": {Id: "p1", Author: ptr("alice"), Published: ptr(published)}},
			&commentpb.Comment{Id: "c1", Post: ptr("p1")},
		)
		posts.changed = func(id string) {
			post := posts.posts[id]
			post.Published = ptr(!post.GetPublished())
			// What the publish or unpublish writes, after changing the post
			comments.rows[0].PostDraft, comments.rows[0].PostAuthor = !post.GetPublished(), ptr(post.GetAuthor())
		}

		if _, err := g.BackfillCommentVisibility(t.Context()); err != nil {
			t.Fatal(err)
		}

		if comments.rows[0].GetPostDraft() != published {
			t.Errorf("a post published at first (%v): its comments' postDraft %v after it changed", published, comments.rows[0].GetPostDraft())
		}

		// Read, read again after the write that it undid, and once more after writing again
		if posts.gets != 3 {
			t.Errorf("%d post reads, want 3", posts.gets)
		}
	}
}

func TestBackfillCommentVisibilityLeavesAPostThatFailsForTheNextAttempt(t *testing.T) {
	g, comments, _ := newBackfillResolver(t,
		map[string]*postpb.Post{"p1": {Id: "p1", Author: ptr("alice"), Published: ptr(true)}, "p2": {Id: "p2", Author: ptr("bob"), Published: ptr(true)}},
		&commentpb.Comment{Id: "c1", Post: ptr("p1")},
		&commentpb.Comment{Id: "c2", Post: ptr("p2")},
	)
	comments.rejects = "p1"

	var logs bytes.Buffer
	g.Logger = slog.New(slog.NewJSONHandler(&logs, nil))

	count, err := g.BackfillCommentVisibility(t.Context())

	if err == nil || err.Error() != "posts left to bring their comments in line with: 1" || count != 1 {
		t.Errorf("BackfillCommentVisibility() = %d, %v; want 1 and the post left", count, err)
	}

	if comments.rows[0].GetPostAuthor() != "" || comments.rows[1].GetPostAuthor() != "bob" {
		t.Errorf("post authors %q and %q, want none and bob", comments.rows[0].GetPostAuthor(), comments.rows[1].GetPostAuthor())
	}

	if want := `"msg":"Failed to bring the comments of a post in line with it; trying again later","post":"p1"`; !strings.Contains(logs.String(), want) {
		t.Errorf("logs %s, want %s", logs.String(), want)
	}
}

func TestBackfillCommentVisibilityLeavesTheCommentsOfAPostWithoutAnAuthorAsTheyAre(t *testing.T) {
	g, comments, _ := newBackfillResolver(t,
		map[string]*postpb.Post{"draft": {Id: "draft"}, "published": {Id: "published", Published: ptr(true)}},
		&commentpb.Comment{Id: "c1", Post: ptr("draft")},
		&commentpb.Comment{Id: "c2", Post: ptr("published")},
	)

	var logs bytes.Buffer
	g.Logger = slog.New(slog.NewJSONHandler(&logs, nil))

	count, err := g.BackfillCommentVisibility(t.Context())

	if err != nil || count != 2 {
		t.Errorf("BackfillCommentVisibility() = %d, %v; want 2 and no error", count, err)
	}

	for _, row := range comments.rows {
		if row.PostAuthor != nil || row.GetPostDraft() {
			t.Errorf("comment %s: post author %q, draft %v; want them as they were", row.GetId(), row.GetPostAuthor(), row.GetPostDraft())
		}
	}

	if want := `"msg":"A draft without an author: its older comments are left as they are","post":"draft"`; !strings.Contains(logs.String(), want) || strings.Count(logs.String(), "without an author") != 1 {
		t.Errorf("logs %s, want %s once", logs.String(), want)
	}
}

func TestBackfillCommentVisibilityStopsAtOnceWhileAServiceIsDown(t *testing.T) {
	g, _, posts := newBackfillResolver(t, nil, &commentpb.Comment{Id: "c1", Post: ptr("p1")}, &commentpb.Comment{Id: "c2", Post: ptr("p2")})
	posts.fails = 1_000

	_, err := g.BackfillCommentVisibility(t.Context())

	if status.Code(err) != codes.Unavailable || posts.gets != 1 {
		t.Errorf("BackfillCommentVisibility() = %v after %d post reads; want UNAVAILABLE after 1", err, posts.gets)
	}
}

// When the post cannot be read back after a write, the write may have undone a publish or unpublish that ran
// meanwhile, and the comments no longer lack their post author: the next attempt must read that post back all the same.
func TestRunCommentVisibilityBackfillReadsBackAPostThatItCouldNotAfterWriting(t *testing.T) {
	retry := BackfillRetry
	BackfillRetry = time.Millisecond
	t.Cleanup(func() { BackfillRetry = retry })

	g, comments, posts := newBackfillResolver(t,
		map[string]*postpb.Post{"p1": {Id: "p1", Author: ptr("alice"), Published: ptr(true)}},
		&commentpb.Comment{Id: "c1", Post: ptr("p1")},
	)
	posts.changed = func(id string) {
		// An unpublish that runs meanwhile: it changes the post, then hides its comments
		posts.posts[id].Published = ptr(false)
		comments.rows[0].PostDraft, comments.rows[0].PostAuthor = true, ptr("alice")
		// The read after the backfill's write, which shows them again, fails
		posts.fails, posts.failing = 1, id
	}

	g.RunCommentVisibilityBackfill(t.Context())

	// Read, the read back that failed, then read, write and read back
	if !comments.rows[0].GetPostDraft() || posts.gets != 4 {
		t.Errorf("postDraft %v after %d post reads; want true after 4", comments.rows[0].GetPostDraft(), posts.gets)
	}
}

func TestRunCommentVisibilityBackfillTriesAgainUntilItIsDone(t *testing.T) {
	retry := BackfillRetry
	BackfillRetry = time.Millisecond
	t.Cleanup(func() { BackfillRetry = retry })

	g, comments, posts := newBackfillResolver(t, map[string]*postpb.Post{"p1": {Id: "p1", Author: ptr("alice"), Published: ptr(true)}}, &commentpb.Comment{Id: "c1", Post: ptr("p1")})
	posts.fails = 2

	g.RunCommentVisibilityBackfill(t.Context())

	// Two failures, then the read and the read again after writing
	if posts.gets != 4 || comments.rows[0].GetPostAuthor() != "alice" {
		t.Errorf("%d post reads, post author %q; want 4 and alice", posts.gets, comments.rows[0].GetPostAuthor())
	}
}

func TestRunCommentVisibilityBackfillCountsThePostsOfEveryAttempt(t *testing.T) {
	retry := BackfillRetry
	BackfillRetry = time.Millisecond
	t.Cleanup(func() { BackfillRetry = retry })

	g, _, posts := newBackfillResolver(t,
		map[string]*postpb.Post{"p1": {Id: "p1", Author: ptr("alice"), Published: ptr(true)}, "p2": {Id: "p2", Author: ptr("alice"), Published: ptr(true)}},
		&commentpb.Comment{Id: "c1", Post: ptr("p1")},
		&commentpb.Comment{Id: "c2", Post: ptr("p2")},
	)
	posts.fails, posts.failing = 1, "p2"

	var logs bytes.Buffer
	g.Logger = slog.New(slog.NewJSONHandler(&logs, nil))

	g.RunCommentVisibilityBackfill(t.Context())

	if want := `"msg":"Brought older comments in line with their posts","posts":2`; !strings.Contains(logs.String(), want) {
		t.Errorf("logs %s, want %s", logs.String(), want)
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
