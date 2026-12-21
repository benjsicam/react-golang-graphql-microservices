// Package loaders batches the calls that the fields of an operation make to the microservices (DataLoader): the
// authors of a page of posts take one call to the users service, not one per post.
//
// The loaders belong to the operation, never to the gateway, so that nothing one user loads is served to another:
// one set per query, per root field of a mutation (which runs after the changes of the ones before it), and per event
// of a subscription (which may come long after the one before).
package loaders

import (
	"context"
	"sync"
	"time"

	"github.com/vikstrous/dataloadgen"
	"google.golang.org/protobuf/proto"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
)

// MaxBatchSize is the most keys one call to a microservice loads: the records of one page of a connection field. The
// microservices refuse a findManyBatch with more values than that.
const MaxBatchSize = querybuild.MaxPageSize

// How long a loader waits for more keys before it calls the microservice.
const batchWait = 2 * time.Millisecond

type contextKey struct{}

// Loaders are the DataLoaders of one operation (or root field, or event).
type Loaders struct {
	Users    *dataloadgen.Loader[string, *model.User]
	Posts    *dataloadgen.Loader[string, *model.Post]
	Comments *dataloadgen.Loader[string, *model.Comment]

	clients     *clients.Clients
	mu          sync.Mutex
	connections map[string]any

	viewerOnce sync.Once
	viewer     *model.User
	viewerErr  error
}

// Viewer is the signed-in user of the operation, or nil for a visitor, found once with load however many fields ask
// (every post and comment checks whether it may show a draft).
func (l *Loaders) Viewer(ctx context.Context, load func(context.Context) (*model.User, error)) (*model.User, error) {
	l.viewerOnce.Do(func() { l.viewer, l.viewerErr = load(ctx) })

	return l.viewer, l.viewerErr
}

// New is a new set of loaders.
func New(c *clients.Clients) *Loaders {
	options := []dataloadgen.Option{dataloadgen.WithBatchCapacity(MaxBatchSize), dataloadgen.WithWait(batchWait)}

	loaders := &Loaders{clients: c, connections: map[string]any{}}

	// Records by id, with one findMany per batch (id in [...]). A record that does not exist fails its own load with
	// NOT_FOUND, as findUnique would.
	loaders.Users = dataloadgen.NewLoader(func(ctx context.Context, ids []string) ([]*model.User, []error) {
		page, err := c.Users.FindMany(ctx, byIDs(ids))
		if err != nil {
			return nil, []error{err}
		}

		found := map[string]*model.User{}
		for _, edge := range page.GetEdges() {
			found[edge.GetNode().GetId()] = model.UserFrom(edge.GetNode())
		}

		return inOrder(ids, found)
	}, options...)

	loaders.Posts = dataloadgen.NewLoader(func(ctx context.Context, ids []string) ([]*model.Post, []error) {
		page, err := c.Posts.FindMany(ctx, byIDs(ids))
		if err != nil {
			return nil, []error{err}
		}

		found := map[string]*model.Post{}
		for _, edge := range page.GetEdges() {
			found[edge.GetNode().GetId()] = model.PostFrom(edge.GetNode())
		}

		return inOrder(ids, found)
	}, options...)

	loaders.Comments = dataloadgen.NewLoader(func(ctx context.Context, ids []string) ([]*model.Comment, []error) {
		page, err := c.Comments.FindMany(ctx, byIDs(ids))
		if err != nil {
			return nil, []error{err}
		}

		found := map[string]*model.Comment{}
		for _, edge := range page.GetEdges() {
			found[edge.GetNode().GetId()] = model.CommentFrom(edge.GetNode())
		}

		return inOrder(ids, found)
	}, options...)

	return loaders
}

// PostsBy is the loader of the posts of many parents (such as the posts of many authors, field "author"), all with
// the same query.
func (l *Loaders) PostsBy(field string, query *commonspb.Query) *dataloadgen.Loader[string, *model.PostsConnection] {
	return connection(l, "posts", field, query, func(ctx context.Context, values []string) ([]*model.PostsConnection, error) {
		result, err := l.clients.Posts.FindManyBatch(ctx, &commonspb.BatchQuery{Query: query, Field: field, Values: values})
		if err != nil {
			return nil, err
		}

		connections := make([]*model.PostsConnection, len(result.GetResults()))
		for i, page := range result.GetResults() {
			connections[i] = model.PostsConnectionFrom(page)
		}

		return connections, nil
	})
}

// CommentsBy is the loader of the comments of many parents (such as the comments of many posts, field "post"), all
// with the same query.
func (l *Loaders) CommentsBy(field string, query *commonspb.Query) *dataloadgen.Loader[string, *model.CommentsConnection] {
	return connection(l, "comments", field, query, func(ctx context.Context, values []string) ([]*model.CommentsConnection, error) {
		result, err := l.clients.Comments.FindManyBatch(ctx, &commonspb.BatchQuery{Query: query, Field: field, Values: values})
		if err != nil {
			return nil, err
		}

		connections := make([]*model.CommentsConnection, len(result.GetResults()))
		for i, page := range result.GetResults() {
			connections[i] = model.CommentsConnectionFrom(page)
		}

		return connections, nil
	})
}

// One loader per connection field and query (search, filter, order and page), since only the parents of a batch may
// differ.
func connection[T any](l *Loaders, service, field string, query *commonspb.Query, load func(context.Context, []string) ([]T, error)) *dataloadgen.Loader[string, T] {
	encoded, _ := proto.MarshalOptions{Deterministic: true}.Marshal(query)
	key := service + "\x00" + field + "\x00" + string(encoded)

	l.mu.Lock()
	defer l.mu.Unlock()

	if existing, ok := l.connections[key]; ok {
		return existing.(*dataloadgen.Loader[string, T])
	}

	loader := dataloadgen.NewLoader(func(ctx context.Context, values []string) ([]T, []error) {
		results, err := load(ctx, values)
		if err != nil {
			return nil, []error{err}
		}

		return results, nil
	}, dataloadgen.WithBatchCapacity(MaxBatchSize), dataloadgen.WithWait(batchWait))

	l.connections[key] = loader

	return loader
}

func byIDs(ids []string) *commonspb.Query {
	return &commonspb.Query{Where: querybuild.Encode(map[string]any{"id": map[string]any{"in": ids}}), Take: int32(len(ids))}
}

func inOrder[T any](ids []string, found map[string]T) ([]T, []error) {
	results := make([]T, len(ids))
	errs := make([]error, len(ids))

	for i, id := range ids {
		if record, ok := found[id]; ok {
			results[i] = record
		} else {
			errs[i] = gqlerr.NotFound()
		}
	}

	return results, errs
}

// With returns a context with a new set of loaders.
func With(ctx context.Context, c *clients.Clients) context.Context {
	return context.WithValue(ctx, contextKey{}, New(c))
}

// For is the loaders of the operation (or root field, or event) being resolved.
func For(ctx context.Context) *Loaders {
	return ctx.Value(contextKey{}).(*Loaders)
}
