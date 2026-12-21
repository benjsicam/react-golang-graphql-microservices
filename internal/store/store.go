// Package store reads and writes the records of a model in PostgreSQL with Prisma's semantics (findMany with Relay
// cursor pagination, findUnique, findFirst, count, create, update, deleteMany), reading records by id through the
// service's cache.
package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/entitycache"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/query"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
)

// DeleteBatchSize is how many records deleteMany looks up, uncaches and deletes at a time.
const DeleteBatchSize = 1000

// TimeFormat is how dates travel in records and messages: ISO 8601 in UTC, with milliseconds, as JavaScript's
// toISOString writes them and the gateway's DateTime scalar expects.
const TimeFormat = "2006-01-02T15:04:05.000Z07:00"

// Row is a record: field names to values (string, int32 or float64, bool, an ISO date string or nil).
type Row = entitycache.Record

// Edge is a record of a page and its cursor.
type Edge struct {
	Node   Row
	Cursor string
}

// PageInfo tells where a page is.
type PageInfo struct {
	StartCursor     string
	EndCursor       string
	HasNextPage     bool
	HasPreviousPage bool
}

// Connection is a page of records.
type Connection struct {
	Edges    []Edge
	PageInfo PageInfo
}

// Store is the records of one model.
type Store struct {
	db     *pgxpool.Pool
	model  *query.Model
	cache  *entitycache.Cache
	entity string
	// The fields create and update may set
	writable []string
	// The fields left out of every read unless select asks for them (a password hash)
	omit []string
}

// Options configure a store.
type Options struct {
	// The name of the records in the cache's keys
	Entity   string
	Writable []string
	Omit     []string
}

// New is the store of a model.
func New(db *pgxpool.Pool, model *query.Model, cache *entitycache.Cache, options Options) *Store {
	return &Store{db: db, model: model, cache: cache, entity: options.Entity, writable: options.Writable, omit: options.Omit}
}

// FindMany is a page of records. A lookup by ids (see query.IDLookup) reads through the cache.
func (s *Store) FindMany(ctx context.Context, args query.FindMany) (Connection, error) {
	if ids, ok := query.IDLookup(args); ok {
		for _, id := range ids {
			if _, err := uuid.Parse(id); err != nil {
				return Connection{}, rpcerr.Invalid(rpcerr.InvalidData)
			}
		}

		records, err := s.cache.ReadMany(ctx, s.entity, ids, s.loadByIDs)
		if err != nil {
			return Connection{}, err
		}

		return idLookupConnection(records), nil
	}

	return s.paginate(ctx, args)
}

// FindUnique is the record of this id, from the cache when it holds it, or nil.
func (s *Store) FindUnique(ctx context.Context, id string) (Row, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, rpcerr.Invalid(rpcerr.InvalidData)
	}

	return s.cache.Read(ctx, s.entity, id, func(ctx context.Context) (Row, error) {
		records, err := s.loadByIDs(ctx, []string{id})
		if err != nil || len(records) == 0 {
			return nil, err
		}

		return records[0], nil
	})
}

// FindFirst is the first record that matches where, with the fields of fieldNames (all but the omitted ones when
// empty), from the database, never the cache, or nil.
func (s *Store) FindFirst(ctx context.Context, where map[string]any, fieldNames []string) (Row, error) {
	// The omitted fields (a password hash) only when select names them
	fields, err := s.fields(fieldNames, false)
	if err != nil {
		return nil, err
	}

	args := &query.Args{}

	condition, err := s.model.Where(args, where)
	if err != nil {
		return nil, err
	}

	rows, err := s.query(ctx, fields, fmt.Sprintf("SELECT %s FROM %s WHERE %s LIMIT 1", s.model.Columns(fields), s.model.QualifiedTable(), condition), args.Values...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return rows[0], nil
}

// Count is how many records match where.
func (s *Store) Count(ctx context.Context, where map[string]any) (int, error) {
	args := &query.Args{}

	condition, err := s.model.Where(args, where)
	if err != nil {
		return 0, err
	}

	var count int64

	err = s.db.QueryRow(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", s.model.QualifiedTable(), condition), args.Values...).Scan(&count)

	return int(count), err
}

// Create creates a record with the writable fields of data, and returns it.
func (s *Store) Create(ctx context.Context, data map[string]any) (Row, error) {
	columns := []string{query.Ident("id"), query.Ident("updated_at")}
	args := &query.Args{}
	values := []string{args.Add(uuid.Must(uuid.NewV7()).String()), "CURRENT_TIMESTAMP"}

	for _, name := range s.writable {
		if value, ok := data[name]; ok {
			field, _ := s.model.Field(name)
			columns = append(columns, query.Ident(field.Column))
			values = append(values, args.Add(value))
		}
	}

	// What was written, but for the omitted fields: a password hash never goes back to the caller
	fields := s.defaultFields()
	sql := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) RETURNING %s", s.model.QualifiedTable(), strings.Join(columns, ", "), strings.Join(values, ", "), s.model.Columns(fields))

	rows, err := s.query(ctx, fields, sql, args.Values...)
	if err != nil {
		return nil, err
	}

	return rows[0], nil
}

// Update sets the writable fields of data on the record of this id, raises its version, uncaches it and returns it.
func (s *Store) Update(ctx context.Context, id string, data map[string]any) (Row, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, rpcerr.Invalid(rpcerr.InvalidData)
	}

	var exists bool
	if err := s.db.QueryRow(ctx, fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE id = $1)", s.model.QualifiedTable()), id).Scan(&exists); err != nil {
		return nil, err
	}

	if !exists {
		return nil, rpcerr.NotFound()
	}

	args := &query.Args{}
	assignments := []string{`"version" = "version" + 1`, `"updated_at" = CURRENT_TIMESTAMP`}

	for _, name := range s.writable {
		if value, ok := data[name]; ok {
			field, _ := s.model.Field(name)
			assignments = append(assignments, query.Ident(field.Column)+" = "+args.Add(value))
		}
	}

	fields := s.defaultFields()
	sql := fmt.Sprintf("UPDATE %s SET %s WHERE id = %s RETURNING %s", s.model.QualifiedTable(), strings.Join(assignments, ", "), args.Add(id), s.model.Columns(fields))

	return entitycache.Write(ctx, s.cache, s.entity, []string{id}, func(ctx context.Context) (Row, error) {
		rows, err := s.query(ctx, fields, sql, args.Values...)
		if err != nil {
			return nil, err
		}

		if len(rows) == 0 {
			return nil, rpcerr.NotFound()
		}

		return rows[0], nil
	})
}

// DeleteMany deletes the records that match where, which must not be empty, and uncaches them. In batches, each
// looking its ids up first, to uncache exactly the records it deletes; until a batch is not full.
func (s *Store) DeleteMany(ctx context.Context, where map[string]any) (int, error) {
	if err := query.RequireWhere(where); err != nil {
		return 0, err
	}

	deleted := 0

	for {
		args := &query.Args{}

		condition, err := s.model.Where(args, where)
		if err != nil {
			return deleted, err
		}

		idField, _ := s.model.Field("id")

		rows, err := s.query(ctx, []query.Field{idField}, fmt.Sprintf("SELECT id FROM %s WHERE %s LIMIT %d", s.model.QualifiedTable(), condition, DeleteBatchSize), args.Values...)
		if err != nil {
			return deleted, err
		}

		if len(rows) == 0 {
			return deleted, nil
		}

		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i], _ = row["id"].(string)
		}

		count, err := entitycache.Write(ctx, s.cache, s.entity, ids, func(ctx context.Context) (int64, error) {
			deleteArgs := &query.Args{}

			deleteCondition, err := s.model.Where(deleteArgs, where)
			if err != nil {
				return 0, err
			}

			tag, err := s.db.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE %s AND id = ANY(%s::uuid[])", s.model.QualifiedTable(), deleteCondition, deleteArgs.Add(ids)), deleteArgs.Values...)

			return tag.RowsAffected(), err
		})
		if err != nil {
			return deleted, err
		}

		deleted += int(count)

		if len(ids) < DeleteBatchSize {
			return deleted, nil
		}
	}
}

// UpdateMany sets data (of the writable fields) on the records that match where (required), and uncaches them. Unlike
// Update, it leaves version and updated_at alone: it is for what a service keeps about another service's records (the
// visibility of a comment's post), not a change of the records themselves. In batches of DeleteBatchSize, by id: each
// batch uncaches every record it read, before the update, since the update may change any of them; one that stopped
// matching since it was read is left as it is (and only uncached). It returns how many records it changed, the count
// so far on an error.
func (s *Store) UpdateMany(ctx context.Context, where, data map[string]any) (int, error) {
	if err := query.RequireWhere(where); err != nil {
		return 0, err
	}

	updateArgs := &query.Args{}
	assignments := []string{}

	for _, name := range s.writable {
		if value, ok := data[name]; ok {
			field, _ := s.model.Field(name)
			assignments = append(assignments, query.Ident(field.Column)+" = "+updateArgs.Add(value))
		}
	}

	if len(assignments) == 0 {
		return 0, rpcerr.Invalid(rpcerr.InvalidData)
	}

	idField, _ := s.model.Field("id")
	updated := 0
	after := ""

	for {
		args := &query.Args{}

		condition, err := s.model.Where(args, where)
		if err != nil {
			return updated, err
		}

		if after != "" {
			condition += " AND id > " + args.Add(after) + "::uuid"
		}

		sql := fmt.Sprintf("SELECT id FROM %s WHERE %s ORDER BY id LIMIT %d", s.model.QualifiedTable(), condition, DeleteBatchSize)

		rows, err := s.query(ctx, []query.Field{idField}, sql, args.Values...)
		if err != nil || len(rows) == 0 {
			return updated, err
		}

		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i], _ = row["id"].(string)
		}

		count, err := entitycache.Write(ctx, s.cache, s.entity, ids, func(ctx context.Context) (int64, error) {
			update, values, err := s.updateStatement(where, assignments, updateArgs.Values, ids)
			if err != nil {
				return 0, err
			}

			tag, err := s.db.Exec(ctx, update, values...)

			return tag.RowsAffected(), err
		})
		if err != nil {
			return updated, err
		}

		updated += int(count)

		if len(ids) < DeleteBatchSize {
			return updated, nil
		}

		after = ids[len(ids)-1]
	}
}

// updateStatement is the UPDATE of a batch of the records that a condition matched. It checks the condition again: a
// record that no longer meets it since it was read is left as it is.
func (s *Store) updateStatement(where map[string]any, assignments []string, values []any, ids []string) (string, []any, error) {
	args := &query.Args{Values: slices.Clone(values)}

	condition, err := s.model.Where(args, where)
	if err != nil {
		return "", nil, err
	}

	statement := fmt.Sprintf("UPDATE %s SET %s WHERE %s AND id = ANY(%s::uuid[])", s.model.QualifiedTable(), strings.Join(assignments, ", "), condition, args.Add(ids))

	return statement, args.Values, nil
}

// IsHealthy is whether the database answers.
func IsHealthy(ctx context.Context, db *pgxpool.Pool) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var one int

	return db.QueryRow(ctx, "SELECT 1").Scan(&one) == nil
}

// Load is the records of these ids that exist, read from the database and never from the cache: the search feed
// sends a record as it is after its change, which a cached copy may not be yet.
func (s *Store) Load(ctx context.Context, ids []string) ([]Row, error) {
	return s.loadByIDs(ctx, ids)
}

// The records of these ids, without the omitted fields, as the cache holds them.
func (s *Store) loadByIDs(ctx context.Context, ids []string) ([]Row, error) {
	fields := s.defaultFields()

	return s.query(ctx, fields, fmt.Sprintf("SELECT %s FROM %s WHERE id = ANY($1::uuid[])", s.model.Columns(fields), s.model.QualifiedTable()), ids)
}

// Relay-style cursor pagination. Records are always ordered by the requested fields and then by id, so the order is
// stable and the cursor (the record id) unique. One extra record is read to tell whether another page exists in the
// direction of travel.
func (s *Store) paginate(ctx context.Context, args query.FindMany) (Connection, error) {
	// A negative take is a backward page with no cursor: the last records, as Prisma's
	take := args.Take
	fromEnd := take < 0 && args.After == "" && args.Before == ""

	if take < 0 {
		take = -take
	}

	if take == 0 {
		take = query.DefaultPageSize
	}

	fields, err := s.fields(args.Select, true)
	if err != nil {
		return Connection{}, err
	}

	orders := slices.Clone(args.OrderBy)
	if !slices.ContainsFunc(orders, func(order query.Order) bool { return order.Field == "id" }) {
		orders = append(orders, query.Order{Field: "id"})
	}

	orderFields := make([]query.Field, len(orders))

	for i, order := range orders {
		field, ok := s.model.Field(order.Field)
		if !ok {
			return Connection{}, rpcerr.Invalid(rpcerr.InvalidQuery)
		}

		orderFields[i] = field
	}

	sqlArgs := &query.Args{}

	condition, err := s.model.Where(sqlArgs, args.Where)
	if err != nil {
		return Connection{}, err
	}

	backward := fromEnd || (args.After == "" && args.Before != "")
	cursor := args.After
	if backward {
		cursor = args.Before
	}

	// Backward: the same order reversed, and the page reversed back
	if backward {
		for i := range orders {
			orders[i].Desc = !orders[i].Desc
		}
	}

	if cursor != "" {
		id, err := query.DecodeCursor(cursor)
		if err != nil {
			return Connection{}, err
		}

		if _, err := uuid.Parse(id); err != nil {
			return Connection{}, rpcerr.Invalid(rpcerr.InvalidCursor)
		}

		values, found, err := s.cursorValues(ctx, orderFields, id)
		if err != nil {
			return Connection{}, err
		}

		// As Prisma: a cursor whose record no longer exists has nothing after it
		if !found {
			return Connection{Edges: []Edge{}, PageInfo: PageInfo{HasNextPage: backward, HasPreviousPage: !backward}}, nil
		}

		condition = "(" + condition + ") AND " + keyset(sqlArgs, orderFields, orders, values)
	}

	terms := make([]string, len(orders))

	for i, order := range orders {
		direction := "ASC"
		if order.Desc {
			direction = "DESC"
		}

		terms[i] = query.Ident(orderFields[i].Column) + " " + direction
	}

	sql := fmt.Sprintf("SELECT %s FROM %s WHERE %s ORDER BY %s LIMIT %d", s.model.Columns(fields), s.model.QualifiedTable(), condition, strings.Join(terms, ", "), take+1)

	records, err := s.query(ctx, fields, sql, sqlArgs.Values...)
	if err != nil {
		return Connection{}, err
	}

	more := len(records) > take
	if more {
		records = records[:take]
	}

	info := PageInfo{}

	switch {
	case backward:
		slices.Reverse(records)
		info.HasNextPage = !fromEnd
		info.HasPreviousPage = more
	case args.After != "":
		info.HasPreviousPage = true
		info.HasNextPage = more
	default:
		info.HasNextPage = more
	}

	return connection(records, info), nil
}

func (s *Store) cursorValues(ctx context.Context, fields []query.Field, id string) ([]any, bool, error) {
	rows, err := s.db.Query(ctx, fmt.Sprintf("SELECT %s FROM %s WHERE id = $1", s.model.Columns(fields), s.model.QualifiedTable()), id)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, false, rows.Err()
	}

	values, err := rows.Values()
	if err != nil {
		return nil, false, err
	}

	// In the text form PostgreSQL infers the type of: the queries run without preparing, so the parameters have none
	for i, value := range values {
		switch v := value.(type) {
		case [16]byte:
			values[i] = uuid.UUID(v).String()
		case time.Time:
			values[i] = v.UTC().Format(time.RFC3339Nano)
		}
	}

	return values, true, nil
}

// The records after the cursor's in this order: those that come after it on the first field, or tie with it on the
// first fields and come after it on the next one. PostgreSQL puts NULLs last in ascending order and first in
// descending order, as Prisma does.
func keyset(args *query.Args, fields []query.Field, orders []query.Order, values []any) string {
	alternatives := make([]string, 0, len(orders))

	for i := range orders {
		conditions := make([]string, 0, i+1)

		for j := 0; j < i; j++ {
			column := query.Ident(fields[j].Column)
			if values[j] == nil {
				conditions = append(conditions, column+" IS NULL")
			} else {
				conditions = append(conditions, column+" = "+args.Add(values[j]))
			}
		}

		column := query.Ident(fields[i].Column)

		switch {
		case !orders[i].Desc && values[i] == nil:
			// Nothing comes after NULL, which is last
			continue
		case !orders[i].Desc:
			conditions = append(conditions, "("+column+" > "+args.Add(values[i])+" OR "+column+" IS NULL)")
		case values[i] == nil:
			conditions = append(conditions, column+" IS NOT NULL")
		default:
			conditions = append(conditions, column+" < "+args.Add(values[i]))
		}

		alternatives = append(alternatives, "("+strings.Join(conditions, " AND ")+")")
	}

	if len(alternatives) == 0 {
		return "FALSE"
	}

	return "(" + strings.Join(alternatives, " OR ") + ")"
}

// The fields to read: those named (and the id, when withID), or every field but the omitted ones.
func (s *Store) fields(names []string, withID bool) ([]query.Field, error) {
	if len(names) == 0 {
		return s.defaultFields(), nil
	}

	fields := make([]query.Field, 0, len(names)+1)

	if withID && !slices.Contains(names, "id") {
		id, _ := s.model.Field("id")
		fields = append(fields, id)
	}

	for _, name := range names {
		field, ok := s.model.Field(name)
		if !ok {
			return nil, rpcerr.Invalid(rpcerr.InvalidQuery)
		}

		fields = append(fields, field)
	}

	return fields, nil
}

func (s *Store) defaultFields() []query.Field {
	fields := make([]query.Field, 0, len(s.model.Fields))

	for _, field := range s.model.Fields {
		if !slices.Contains(s.omit, field.Name) {
			fields = append(fields, field)
		}
	}

	return fields
}

func (s *Store) query(ctx context.Context, fields []query.Field, sql string, args ...any) ([]Row, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}

	records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Row, error) {
		values, err := row.Values()
		if err != nil {
			return nil, err
		}

		record := make(Row, len(fields))

		for i, field := range fields {
			record[field.Name] = serialize(values[i])
		}

		return record, nil
	})
	if err != nil {
		return nil, err
	}

	return records, nil
}

// A value of the database as records carry it: uuids as strings, dates as ISO strings.
func serialize(value any) any {
	switch v := value.(type) {
	case [16]byte:
		return uuid.UUID(v).String()
	case time.Time:
		return v.UTC().Format(TimeFormat)
	default:
		return v
	}
}

// The page that findMany answers an id lookup with: every record found, in id order, as the database would sort them.
func idLookupConnection(records []Row) Connection {
	slices.SortFunc(records, func(a, b Row) int {
		return strings.Compare(a["id"].(string), b["id"].(string))
	})

	return connection(records, PageInfo{})
}

func connection(records []Row, info PageInfo) Connection {
	edges := make([]Edge, len(records))

	for i, record := range records {
		id, _ := record["id"].(string)
		edges[i] = Edge{Node: record, Cursor: query.EncodeCursor(id)}
	}

	if len(edges) > 0 {
		info.StartCursor = edges[0].Cursor
		info.EndCursor = edges[len(edges)-1].Cursor
	}

	return Connection{Edges: edges, PageInfo: info}
}
