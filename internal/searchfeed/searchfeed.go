// Package searchfeed serves a service's search feed (search.SearchFeedService): the changes to its searchable records
// that the search index has yet to take, which a trigger queues in the service's search_outbox table in the
// transaction of each change (see the services' search_outbox migrations).
package searchfeed

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/store"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry"
)

// The sizes of a page of changes.
const (
	DefaultPageSize = 100
	MaxPageSize     = 1000
)

// The messages of the requests the feed refuses.
const (
	InvalidPageSize = "The page size must be between 1 and 1000."
	TooManyChanges  = "At most 1000 changes are acknowledged at once."
)

// Source is what a service's feed is made of: its table, the store that reads its records, and what the index keeps
// of a record.
type Source struct {
	DB     *pgxpool.Pool
	Schema string
	// The table of the records, whose trigger fills the outbox
	Table    string
	Store    *store.Store
	Document func(store.Row) *searchpb.SearchDocument
}

// Server implements search.SearchFeedService.
type Server struct {
	searchpb.UnimplementedSearchFeedServiceServer

	source Source
}

// NewServer is the feed of a source.
func NewServer(source Source) *Server { return &Server{source: source} }

func (s *Server) outbox() string { return pgx.Identifier{s.source.Schema, "search_outbox"}.Sanitize() }

// ListChanges is the oldest changes not yet acknowledged, each with its record as it is now. The record is read after
// its change, so it is never older than the change: a change that a later one overtook is indexed with the later
// record, which the later change then indexes again.
func (s *Server) ListChanges(ctx context.Context, input *searchpb.ListChangesInput) (*searchpb.ListChangesPayload, error) {
	// search-svc reads the feed every second or so: its queries are not traced (see grpcserver.Traced)
	ctx = telemetry.Untraced(ctx)
	size := input.GetPageSize()

	switch {
	case size < 0 || size > MaxPageSize:
		return nil, rpcerr.Invalid(InvalidPageSize)
	case size == 0:
		size = DefaultPageSize
	}

	rows, err := s.source.DB.Query(ctx, "SELECT seq, record::text FROM "+s.outbox()+" ORDER BY seq LIMIT $1", size)
	if err != nil {
		return nil, err
	}

	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*searchpb.SearchChange, error) {
		change := &searchpb.SearchChange{}

		return change, row.Scan(&change.Sequence, &change.Id)
	})
	if err != nil || len(changes) == 0 {
		return &searchpb.ListChangesPayload{Changes: changes}, err
	}

	ids := make([]string, len(changes))
	for i, change := range changes {
		ids[i] = change.GetId()
	}

	records, err := s.source.Store.Load(ctx, ids)
	if err != nil {
		return nil, err
	}

	documents := make(map[string]*searchpb.SearchDocument, len(records))
	for _, record := range records {
		documents[store.Text(record, "id")] = s.source.Document(record)
	}

	for _, change := range changes {
		change.Document = documents[change.GetId()]
	}

	return &searchpb.ListChangesPayload{Changes: changes}, nil
}

// AckChanges takes the changes of these sequences off the queue. They are named one by one, not "up to" the last one:
// a transaction that took an earlier sequence but committed later is still to be indexed.
func (s *Server) AckChanges(ctx context.Context, input *searchpb.AckChangesInput) (*searchpb.AckChangesPayload, error) {
	if len(input.GetSequences()) > MaxPageSize {
		return nil, rpcerr.Invalid(TooManyChanges)
	}

	if len(input.GetSequences()) > 0 {
		if _, err := s.source.DB.Exec(ctx, "DELETE FROM "+s.outbox()+" WHERE seq = ANY($1::bigint[])", input.GetSequences()); err != nil {
			return nil, err
		}
	}

	return &searchpb.AckChangesPayload{}, nil
}

// QueueReindex queues a change for every record, in one statement, so that a new index gets every record that exists,
// and every change made since through the trigger.
func (s *Server) QueueReindex(ctx context.Context, _ *searchpb.QueueReindexInput) (*searchpb.QueueReindexPayload, error) {
	var last int64

	table := pgx.Identifier{s.source.Schema, s.source.Table}.Sanitize()

	err := s.source.DB.QueryRow(ctx, "WITH queued AS (INSERT INTO "+s.outbox()+" (record) SELECT id FROM "+table+
		" ORDER BY created_at RETURNING seq) SELECT coalesce(max(seq), 0) FROM queued").Scan(&last)
	if err != nil {
		return nil, err
	}

	return &searchpb.QueueReindexPayload{LastSequence: last}, nil
}
