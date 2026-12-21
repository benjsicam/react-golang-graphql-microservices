package main

import (
	"context"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/grpcserver"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/query"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/service"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/store"
)

// NotAllowed is the error of a change to another user's comment.
const NotAllowed = "You are not allowed to modify this comment."

// NewModel is the comments table, as the API names its fields.
func NewModel(schema string) *query.Model {
	return query.NewModel(schema, "comments",
		query.Field{Name: "id", Column: "id", Type: query.UUID},
		query.Field{Name: "text", Column: "text", Type: query.String, Nullable: true},
		query.Field{Name: "author", Column: "author", Type: query.UUID, Nullable: true},
		query.Field{Name: "post", Column: "post", Type: query.UUID, Nullable: true},
		query.Field{Name: "createdAt", Column: "created_at", Type: query.DateTime},
		query.Field{Name: "updatedAt", Column: "updated_at", Type: query.DateTime},
		query.Field{Name: "version", Column: "version", Type: query.Int},
		// What the gateway keeps here of the comment's post (see SetPostVisibility)
		query.Field{Name: "postDraft", Column: "post_draft", Type: query.Bool},
		query.Field{Name: "postAuthor", Column: "post_author", Type: query.UUID, Nullable: true},
	)
}

// NewStore is the store of comments.
func NewStore(deps service.Dependencies) *store.Store {
	return store.New(deps.DB, NewModel(deps.Schema), deps.Cache, store.Options{
		Entity:   "comment",
		Writable: []string{"text", "author", "post", "postDraft", "postAuthor"},
	})
}

// Server implements comment.CommentsService.
type Server struct {
	commentpb.UnimplementedCommentsServiceServer
	store *store.Store
}

// NewServer is the gRPC service of comments.
func NewServer(comments *store.Store) *Server {
	return &Server{store: comments}
}

func (s *Server) FindMany(ctx context.Context, q *commonspb.Query) (*commentpb.FindCommentsPayload, error) {
	args, err := query.ParseFindMany(q)
	if err != nil {
		return nil, err
	}

	return s.findMany(ctx, args)
}

// FindManyBatch is a page of comments for each value of the batch's field, in the order of the values: the comments of many
// posts at once, with the same query for each.
func (s *Server) FindManyBatch(ctx context.Context, batch *commonspb.BatchQuery) (*commentpb.FindCommentsBatchPayload, error) {
	args, err := query.ParseFindMany(batch.GetQuery())
	if err != nil {
		return nil, err
	}

	wheres, err := query.BatchWheres(batch.GetField(), batch.GetValues(), args.Where)
	if err != nil {
		return nil, err
	}

	results := make([]*commentpb.FindCommentsPayload, len(wheres))
	group, ctx := errgroup.WithContext(ctx)

	for i, where := range wheres {
		group.Go(func() error {
			pageArgs := args
			pageArgs.Where = where

			page, err := s.findMany(ctx, pageArgs)
			results[i] = page

			return err
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}

	return &commentpb.FindCommentsBatchPayload{Results: results}, nil
}

func (s *Server) FindUnique(ctx context.Context, id *commonspb.Id) (*commentpb.Comment, error) {
	row, err := s.store.FindUnique(ctx, id.GetId())
	if err != nil {
		return nil, err
	}

	if row == nil {
		return nil, rpcerr.NotFound()
	}

	return toComment(row), nil
}

func (s *Server) FindFirst(ctx context.Context, q *commonspb.Query) (*commentpb.Comment, error) {
	where, err := query.ParseWhere(q.GetWhere())
	if err != nil {
		return nil, err
	}

	row, err := s.store.FindFirst(ctx, where, q.GetSelect())
	if err != nil {
		return nil, err
	}

	if row == nil {
		return nil, rpcerr.NotFound()
	}

	return toComment(row), nil
}

func (s *Server) Count(ctx context.Context, q *commonspb.Query) (*commonspb.Count, error) {
	where, err := query.ParseWhere(q.GetWhere())
	if err != nil {
		return nil, err
	}

	count, err := s.store.Count(ctx, where)
	if err != nil {
		return nil, err
	}

	return &commonspb.Count{Count: int32(count)}, nil
}

func (s *Server) Create(ctx context.Context, input *commentpb.CreateCommentInput) (*commentpb.Comment, error) {
	data := map[string]any{}
	store.Set(data, "text", input.Text)
	store.Set(data, "author", input.Author)
	store.Set(data, "post", input.Post)
	store.Set(data, "postDraft", input.PostDraft)
	store.Set(data, "postAuthor", input.PostAuthor)

	row, err := s.store.Create(ctx, data)
	if err != nil {
		return nil, err
	}

	return toComment(row), nil
}

// Update changes a comment of the user named in the call's metadata (see grpcserver.UserKey): PERMISSION_DENIED for
// another user's comment.
func (s *Server) Update(ctx context.Context, input *commentpb.UpdateCommentInput) (*commentpb.Comment, error) {
	current, err := s.store.FindUnique(ctx, input.GetId())
	if err != nil {
		return nil, err
	}

	if current == nil {
		return nil, rpcerr.NotFound()
	}

	if store.Text(current, "author") != grpcserver.User(ctx) {
		return nil, rpcerr.PermissionDenied(NotAllowed)
	}

	row, err := s.store.Update(ctx, input.GetId(), updateData(input.GetData()))
	if err != nil {
		return nil, err
	}

	return toComment(row), nil
}

// updateData is what an update of a comment changes: its text, as its author edits it. A comment stays on its post and
// with its author, and its post's visibility is SetPostVisibility's to change, for every comment of the post at once.
func updateData(comment *commentpb.Comment) map[string]any {
	data := map[string]any{}

	if comment != nil {
		store.Set(data, "text", comment.Text)
	}

	return data
}

func (s *Server) DeleteMany(ctx context.Context, q *commonspb.Query) (*commonspb.Count, error) {
	where, err := query.ParseWhere(q.GetWhere())
	if err != nil {
		return nil, err
	}

	count, err := s.store.DeleteMany(ctx, where)
	if err != nil {
		return nil, err
	}

	return &commonspb.Count{Count: int32(count)}, nil
}

func (s *Server) findMany(ctx context.Context, args query.FindMany) (*commentpb.FindCommentsPayload, error) {
	page, err := s.store.FindMany(ctx, args)
	if err != nil {
		return nil, err
	}

	edges := make([]*commentpb.CommentEdge, len(page.Edges))
	for i, edge := range page.Edges {
		edges[i] = &commentpb.CommentEdge{Node: toComment(edge.Node), Cursor: edge.Cursor}
	}

	return &commentpb.FindCommentsPayload{Edges: edges, PageInfo: store.ProtoPageInfo(page.PageInfo)}, nil
}

// SetPostVisibility records, on every comment of a post, whether the post is a draft and who wrote it.
func (s *Server) SetPostVisibility(ctx context.Context, visibility *commentpb.PostVisibility) (*commonspb.Count, error) {
	if _, err := uuid.Parse(visibility.GetPost()); err != nil {
		return nil, rpcerr.Invalid(rpcerr.InvalidData)
	}

	if _, err := uuid.Parse(visibility.GetAuthor()); err != nil {
		return nil, rpcerr.Invalid(rpcerr.InvalidData)
	}

	count, err := s.store.UpdateMany(ctx, map[string]any{"post": visibility.GetPost()}, map[string]any{"postDraft": visibility.GetDraft(), "postAuthor": visibility.GetAuthor()})
	if err != nil {
		return nil, err
	}

	return &commonspb.Count{Count: int32(count)}, nil
}

func toComment(row store.Row) *commentpb.Comment {
	// A comment cached before the field existed has none: it reads as visible
	draft := store.OptionalBool(row, "postDraft")

	return &commentpb.Comment{
		Id:         store.Text(row, "id"),
		Text:       store.OptionalText(row, "text"),
		Author:     store.OptionalText(row, "author"),
		Post:       store.OptionalText(row, "post"),
		CreatedAt:  store.Text(row, "createdAt"),
		UpdatedAt:  store.Text(row, "updatedAt"),
		Version:    store.Int(row, "version"),
		PostDraft:  draft != nil && *draft,
		PostAuthor: store.OptionalText(row, "postAuthor"),
	}
}
