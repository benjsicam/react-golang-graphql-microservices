package graph

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/auth"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/loaders"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
)

// The record types of the schema, as search-svc names them.
var searchTypes = map[model.SearchType]searchpb.RecordType{
	model.SearchTypePost:    searchpb.RecordType_RECORD_TYPE_POST,
	model.SearchTypeComment: searchpb.RecordType_RECORD_TYPE_COMMENT,
	model.SearchTypeUser:    searchpb.RecordType_RECORD_TYPE_USER,
}

// Search finds the posts, comments and users (by name) that the viewer may see, through search-svc. While search-svc
// or OpenSearch is down, it is SERVICE_UNAVAILABLE, and nothing else fails with it.
func (r *queryResolver) Search(ctx context.Context, after *string, author *string, first *int, from *model.DateTime, q string, sort *model.SearchSort, to *model.DateTime, types []model.SearchType) (*model.SearchConnection, error) {
	q = strings.TrimSpace(q)

	if err := checkLength("q", &q, MaxSearchLength, 1); err != nil {
		return nil, err
	}

	if first != nil && (*first < 1 || *first > MaxSearchPageSize) {
		return nil, gqlerr.UserInput(fmt.Sprintf("first must be between 1 and %d.", MaxSearchPageSize))
	}

	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "searchPerIp", Key: clientIP(ctx)}); err != nil {
		return nil, err
	}

	viewer, err := r.viewer(ctx)
	if err != nil {
		return nil, err
	}

	input := &searchpb.SearchInput{Query: q, Author: deref(author), From: string(deref(from)), To: string(deref(to)), After: deref(after)}

	if first != nil {
		input.First = int32(*first)
	}

	if sort != nil && *sort == model.SearchSortNewest {
		input.Sort = searchpb.SearchSort_SEARCH_SORT_NEWEST
	}

	for _, searchType := range types {
		input.Types = append(input.Types, searchTypes[searchType])
	}

	if viewer != nil {
		input.Viewer = viewer.ID
	}

	found, err := r.Clients.Search.Search(ctx, input)
	if code := status.Code(err); code == codes.Unavailable || code == codes.DeadlineExceeded {
		return nil, &gqlerr.ExposedError{Message: gqlerr.SearchUnavailable, Code: gqlerr.ServiceUnavailable}
	}

	if err != nil {
		return nil, err
	}

	edges, err := r.searchEdges(ctx, viewer, found.GetHits())
	if err != nil {
		return nil, err
	}

	// The hits left out are not counted either, so that a search whose records fit on one page counts what it shows,
	// and a record the viewer may not see adds nothing to the count.
	left := len(found.GetHits()) - len(edges)
	connection := &model.SearchConnection{
		Edges:      edges,
		PageInfo:   &model.PageInfo{HasNextPage: found.GetHasNextPage(), HasPreviousPage: deref(after) != ""},
		TotalCount: max(0, int(found.GetTotalCount())-left),
	}

	if hits := found.GetHits(); len(hits) > 0 {
		connection.PageInfo.StartCursor = hits[0].GetCursor()
		connection.PageInfo.EndCursor = hits[len(hits)-1].GetCursor()
	}

	return connection, nil
}

// searchEdges are the records of the hits, in their order, read through the operation's loaders (one call per type).
// The index can be a moment behind: a record deleted since is left out, and so is one that the viewer may no longer
// see, as every other read of posts and comments checks.
func (r *Resolver) searchEdges(ctx context.Context, viewer *model.User, hits []*searchpb.SearchHit) ([]*model.SearchEdge, error) {
	load := loaders.For(ctx)
	thunks := make([]func() (model.SearchResult, error), len(hits))

	for i, hit := range hits {
		switch hit.GetType() {
		case searchpb.RecordType_RECORD_TYPE_POST:
			thunk := load.Posts.LoadThunk(ctx, hit.GetId())
			thunks[i] = func() (model.SearchResult, error) {
				post, err := thunk()
				if err != nil || !canSee(viewer, post) {
					return nil, err
				}

				return post, nil
			}
		case searchpb.RecordType_RECORD_TYPE_COMMENT:
			thunk := load.Comments.LoadThunk(ctx, hit.GetId())
			thunks[i] = func() (model.SearchResult, error) {
				comment, err := thunk()
				if err != nil || !canSeeComment(viewer, comment) {
					return nil, err
				}

				return comment, nil
			}
		case searchpb.RecordType_RECORD_TYPE_USER:
			thunk := load.Users.LoadThunk(ctx, hit.GetId())
			thunks[i] = func() (model.SearchResult, error) {
				user, err := thunk()
				if err != nil {
					return nil, err
				}

				return user, nil
			}
		default:
			thunks[i] = func() (model.SearchResult, error) { return nil, nil }
		}
	}

	edges := make([]*model.SearchEdge, 0, len(hits))

	for i, hit := range hits {
		node, err := thunks[i]()
		if gqlerr.IsNotFound(err) || (err == nil && node == nil) {
			continue
		}

		if err != nil {
			return nil, err
		}

		edges = append(edges, &model.SearchEdge{Cursor: hit.GetCursor(), Score: float64(hit.GetScore()), Highlights: highlights(hit.GetHighlights()), Node: node})
	}

	return edges, nil
}

func highlights(source []*searchpb.Highlight) []*model.Highlight {
	result := make([]*model.Highlight, len(source))

	for i, highlight := range source {
		parts := make([]*model.HighlightPart, len(highlight.GetParts()))
		for j, part := range highlight.GetParts() {
			parts[j] = &model.HighlightPart{Text: part.GetText(), Match: part.GetMatch()}
		}

		result[i] = &model.Highlight{Field: highlight.GetField(), Parts: parts}
	}

	return result
}

// canSeeComment tells whether the viewer may read a comment: one on a draft is the draft's author's alone.
func canSeeComment(user *model.User, comment *model.Comment) bool {
	return !comment.PostDraft || (user != nil && user.ID == comment.PostAuthor)
}

// deref is the value a pointer points to, or its type's zero value.
func deref[T any](value *T) T {
	if value == nil {
		var zero T

		return zero
	}

	return *value
}
