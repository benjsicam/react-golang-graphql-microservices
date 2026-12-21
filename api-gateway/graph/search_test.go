package graph

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/auth"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/loaders"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/reqctx"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
)

const (
	searchAuthor = "2b9c6f0e-3d4a-4e5b-8c7d-1a2b3c4d5e6f"
	searchOther  = "7e1d2c3b-4a5f-4e6d-9c8b-0a1b2c3d4e5f"
)

type fakeSearch struct {
	searchpb.SearchServiceClient

	input *searchpb.SearchInput
	found *searchpb.SearchPayload
	err   error
}

func (f *fakeSearch) Search(_ context.Context, in *searchpb.SearchInput, _ ...grpc.CallOption) (*searchpb.SearchPayload, error) {
	f.input = in

	return f.found, f.err
}

// The records the microservices still hold: a hit on any other id was deleted since it was indexed.
type searchPosts struct {
	postpb.PostsServiceClient
	posts []*postpb.Post
}

func (f searchPosts) FindMany(context.Context, *commonspb.Query, ...grpc.CallOption) (*postpb.FindPostsPayload, error) {
	payload := &postpb.FindPostsPayload{}
	for _, post := range f.posts {
		payload.Edges = append(payload.Edges, &postpb.PostEdge{Node: post})
	}

	return payload, nil
}

type searchComments struct {
	commentpb.CommentsServiceClient
	comments []*commentpb.Comment
}

func (f searchComments) FindMany(context.Context, *commonspb.Query, ...grpc.CallOption) (*commentpb.FindCommentsPayload, error) {
	payload := &commentpb.FindCommentsPayload{}
	for _, comment := range f.comments {
		payload.Edges = append(payload.Edges, &commentpb.CommentEdge{Node: comment})
	}

	return payload, nil
}

type searchUsers struct {
	userpb.UsersServiceClient
	users []*userpb.User
}

func (f searchUsers) FindMany(context.Context, *commonspb.Query, ...grpc.CallOption) (*userpb.FindUsersPayload, error) {
	payload := &userpb.FindUsersPayload{}
	for _, user := range f.users {
		payload.Edges = append(payload.Edges, &userpb.UserEdge{Node: user})
	}

	return payload, nil
}

type searchFixture struct {
	query  *queryResolver
	search *fakeSearch
}

func newSearchFixture(t *testing.T) *searchFixture {
	t.Helper()

	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })

	users := searchUsers{users: []*userpb.User{{Id: searchAuthor, Name: ptr("Jane")}}}
	search := &fakeSearch{found: &searchpb.SearchPayload{}}
	c := &clients.Clients{
		Users: users,
		Posts: searchPosts{posts: []*postpb.Post{
			{Id: "published", Title: ptr("Published"), Published: ptr(true), Author: ptr(searchAuthor)},
			{Id: "draft", Title: ptr("Draft"), Published: ptr(false), Author: ptr(searchAuthor)},
		}},
		Comments: searchComments{comments: []*commentpb.Comment{
			{Id: "on-published", Text: ptr("Nice"), Post: ptr("published"), PostAuthor: ptr(searchAuthor)},
			{Id: "on-draft", Text: ptr("Early"), Post: ptr("draft"), PostDraft: true, PostAuthor: ptr(searchAuthor)},
		}},
		Search: search,
	}
	logger := slog.New(slog.DiscardHandler)

	return &searchFixture{
		query:  &queryResolver{&Resolver{Clients: c, Auth: auth.New(auth.Options{AccessSecret: "access", RefreshSecret: "refresh"}, client, users, logger), Logger: logger}},
		search: search,
	}
}

// as is an operation of the viewer (nil for a visitor) from a client address.
func (f *searchFixture) as(viewer *model.User, ip string) context.Context {
	ctx := loaders.With(reqctx.With(context.Background(), &reqctx.Request{ClientIP: ip}), f.query.Clients)
	_, _ = loaders.For(ctx).Viewer(ctx, func(context.Context) (*model.User, error) { return viewer, nil })

	return ctx
}

func (f *searchFixture) run(ctx context.Context, q string) (*model.SearchConnection, error) {
	return f.query.Search(ctx, nil, nil, nil, nil, q, nil, nil, nil)
}

func hit(recordType searchpb.RecordType, id string) *searchpb.SearchHit {
	return &searchpb.SearchHit{Type: recordType, Id: id, Cursor: "cursor-" + id, Score: 1}
}

func nodeIDs(connection *model.SearchConnection) []string {
	ids := make([]string, len(connection.Edges))

	for i, edge := range connection.Edges {
		switch node := edge.Node.(type) {
		case *model.Post:
			ids[i] = "post " + node.ID
		case *model.Comment:
			ids[i] = "comment " + node.ID
		case *model.User:
			ids[i] = "user " + node.ID
		}
	}

	return ids
}

// The index can be a moment behind the records: the gateway leaves out what was deleted since, and what the viewer
// may not see (a draft, or a comment on one) whatever search-svc answered, and does not count them either.
func TestSearchChecksEveryRecordAgain(t *testing.T) {
	f := newSearchFixture(t)
	f.search.found = &searchpb.SearchPayload{TotalCount: 6, Hits: []*searchpb.SearchHit{
		hit(searchpb.RecordType_RECORD_TYPE_POST, "published"),
		hit(searchpb.RecordType_RECORD_TYPE_POST, "draft"),
		hit(searchpb.RecordType_RECORD_TYPE_POST, "deleted"),
		hit(searchpb.RecordType_RECORD_TYPE_COMMENT, "on-published"),
		hit(searchpb.RecordType_RECORD_TYPE_COMMENT, "on-draft"),
		hit(searchpb.RecordType_RECORD_TYPE_USER, searchAuthor),
	}}

	cases := []struct {
		name   string
		viewer *model.User
		want   []string
	}{
		{"a visitor", nil, []string{"post published", "comment on-published", "user " + searchAuthor}},
		{"another user", &model.User{ID: searchOther}, []string{"post published", "comment on-published", "user " + searchAuthor}},
		{"the author", &model.User{ID: searchAuthor}, []string{"post published", "post draft", "comment on-published", "comment on-draft", "user " + searchAuthor}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, err := f.run(f.as(c.viewer, "203.0.113.1"), "hello")
			if err != nil {
				t.Fatal(err)
			}

			if got := strings.Join(nodeIDs(found), ", "); got != strings.Join(c.want, ", ") {
				t.Fatalf("records: %s, want %s", got, strings.Join(c.want, ", "))
			}

			if found.TotalCount != len(c.want) {
				t.Fatalf("total count: %d, want %d", found.TotalCount, len(c.want))
			}

			// The page's cursors are those of the hits searched, shown or not, so that the next page starts after them
			if found.PageInfo.StartCursor != "cursor-published" || found.PageInfo.EndCursor != "cursor-"+searchAuthor {
				t.Fatalf("page info: %+v", found.PageInfo)
			}

			wantViewer := ""
			if c.viewer != nil {
				wantViewer = c.viewer.ID
			}

			if f.search.input.GetViewer() != wantViewer {
				t.Fatalf("viewer sent to search-svc: %q, want %q", f.search.input.GetViewer(), wantViewer)
			}
		})
	}
}

// The arguments reach search-svc as given, the query trimmed.
func TestSearchSendsItsArguments(t *testing.T) {
	f := newSearchFixture(t)
	from, to, sort, first, after := model.DateTime("2026-01-01T00:00:00Z"), model.DateTime("2026-02-01T00:00:00Z"), model.SearchSortNewest, 5, "next"

	_, err := f.query.Search(f.as(nil, "203.0.113.1"), &after, ptr(searchAuthor), &first, &from, "  hello world  ", &sort, &to, []model.SearchType{model.SearchTypePost, model.SearchTypeUser})
	if err != nil {
		t.Fatal(err)
	}

	in := f.search.input
	if in.GetQuery() != "hello world" || in.GetAuthor() != searchAuthor || in.GetFirst() != 5 || in.GetAfter() != "next" ||
		in.GetFrom() != string(from) || in.GetTo() != string(to) || in.GetSort() != searchpb.SearchSort_SEARCH_SORT_NEWEST ||
		len(in.GetTypes()) != 2 || in.GetTypes()[0] != searchpb.RecordType_RECORD_TYPE_POST || in.GetTypes()[1] != searchpb.RecordType_RECORD_TYPE_USER {
		t.Fatalf("search input: %v", in)
	}
}

func TestSearchRefusesInvalidArguments(t *testing.T) {
	f := newSearchFixture(t)
	ctx := f.as(nil, "203.0.113.1")

	cases := []struct {
		name  string
		q     string
		first int
		want  string
	}{
		{"an empty query", "   ", 20, "q must be 1 to 200 characters."},
		{"a query over 200 characters", strings.Repeat("é", 201), 20, "q must be 1 to 200 characters."},
		{"no results asked for", "hello", 0, "first must be between 1 and 50."},
		{"more than a page", "hello", 51, "first must be between 1 and 50."},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := f.query.Search(ctx, nil, nil, &c.first, nil, c.q, nil, nil, nil)
			if err == nil || err.Error() != gqlerr.UserInput(c.want).Error() {
				t.Fatalf("error: %v, want %s", err, c.want)
			}
		})
	}

	if f.search.input != nil {
		t.Fatalf("search-svc was asked: %v", f.search.input)
	}

	if _, err := f.run(ctx, strings.Repeat("é", 200)); err != nil {
		t.Fatalf("a query of 200 characters: %v", err)
	}
}

// While search-svc or OpenSearch is down, search says so in a code of its own, which clients can tell from a bug.
func TestSearchIsUnavailableWhileSearchSvcIsDown(t *testing.T) {
	f := newSearchFixture(t)

	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded} {
		f.search.err = status.Error(code, "down")

		_, err := f.run(f.as(nil, "203.0.113.1"), "hello")

		var exposed *gqlerr.ExposedError
		if !errors.As(err, &exposed) || exposed.Code != gqlerr.ServiceUnavailable || exposed.Message != gqlerr.SearchUnavailable {
			t.Fatalf("%s: %v", code, err)
		}
	}
}

// Searches are limited per client address, so that one client cannot keep OpenSearch busy for everyone.
func TestSearchIsRateLimitedPerAddress(t *testing.T) {
	f := newSearchFixture(t)

	for range 120 {
		if _, err := f.run(f.as(nil, "203.0.113.1"), "hello"); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := f.run(f.as(nil, "203.0.113.1"), "hello"); !isRateLimited(err) {
		t.Fatalf("the 121st search from the same address: %v", err)
	}

	if _, err := f.run(f.as(nil, "198.51.100.7"), "hello"); err != nil {
		t.Fatalf("a search from another address: %v", err)
	}
}
