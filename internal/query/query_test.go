package query

import (
	"reflect"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
)

var posts = NewModel("public", "posts",
	Field{Name: "id", Column: "id", Type: UUID},
	Field{Name: "title", Column: "title", Type: String},
	Field{Name: "published", Column: "published", Type: Bool},
	Field{Name: "age", Column: "age", Type: Int, Nullable: true},
	Field{Name: "createdAt", Column: "created_at", Type: DateTime},
)

func where(t *testing.T, json string) (string, []any, error) {
	t.Helper()

	parsed, err := ParseWhere(json)
	if err != nil {
		t.Fatalf("ParseWhere(%s): %v", json, err)
	}

	args := &Args{}
	sql, err := posts.Where(args, parsed)

	return sql, args.Values, err
}

func TestWhere(t *testing.T) {
	const id = "0190a7b4-6a33-7cc2-9b6a-1c1f5e2d9a10"

	tests := []struct {
		name, where, sql string
		values           []any
	}{
		{"empty", `{}`, `TRUE`, nil},
		{"equals shorthand", `{"title":"Hello"}`, `"title" = $1`, []any{"Hello"}},
		{"null", `{"age":null}`, `"age" IS NULL`, nil},
		{"contains, insensitive", `{"title":{"contains":"50%_off","mode":"insensitive"}}`, `"title" ILIKE $1 ESCAPE '\'`, []any{`%50\%\_off%`}},
		{"in", `{"id":{"in":["` + id + `"]}}`, `"id" IN ($1)`, []any{id}},
		{"after an id, as the gateway's backfill pages", `{"id":{"gt":"` + id + `"}}`, `"id" > $1`, []any{id}},
		{"range", `{"age":{"gte":18,"lt":30}}`, `("age" >= $1 AND "age" < $2)`, []any{int32(18), int32(30)}},
		{"nested not with its own mode", `{"title":{"not":{"equals":"A","mode":"insensitive"}}}`, `NOT (LOWER("title") = LOWER($1))`, []any{"A"}},
		{"OR and NOT", `{"OR":[{"published":true},{"title":"a"}],"NOT":{"age":3}}`, ``, nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sql, values, err := where(t, test.where)
			if err != nil {
				t.Fatalf("error: %v", err)
			}

			if test.sql != "" && sql != test.sql {
				t.Errorf("sql = %s, want %s", sql, test.sql)
			}

			if test.values != nil && !reflect.DeepEqual(values, test.values) {
				t.Errorf("values = %#v, want %#v", values, test.values)
			}
		})
	}
}

func TestWhereRefusesUnknownFieldsAndBadValues(t *testing.T) {
	for json, code := range map[string]codes.Code{
		`{"password":"x"}`:            codes.InvalidArgument,
		`{"title":{"regex":"x"}}`:     codes.InvalidArgument,
		`{"id":"not-a-uuid"}`:         codes.InvalidArgument,
		`{"published":"yes"}`:         codes.InvalidArgument,
		`{"title":null}`:              codes.InvalidArgument,
		`{"createdAt":{"gt":"soon"}}`: codes.InvalidArgument,
	} {
		_, _, err := where(t, json)
		if status.Code(err) != code {
			t.Errorf("%s: %v, want %s", json, err, code)
		}
	}
}

func TestParseOrderBy(t *testing.T) {
	orders, err := ParseOrderBy(`[{"title":"asc"},{"createdAt":"desc"}]`)
	if err != nil {
		t.Fatal(err)
	}

	want := []Order{{Field: "title"}, {Field: "createdAt", Desc: true}}
	if !reflect.DeepEqual(orders, want) {
		t.Fatalf("orders = %#v, want %#v", orders, want)
	}

	for _, bad := range []string{`{"title":"up"}`, `[{"title":"asc","id":"asc"}]`, `nope`} {
		if _, err := ParseOrderBy(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func TestCursor(t *testing.T) {
	const id = "0190a7b4-6a33-7cc2-9b6a-1c1f5e2d9a10"

	decoded, err := DecodeCursor(EncodeCursor(id))
	if err != nil || decoded != id {
		t.Fatalf("round trip: %q, %v", decoded, err)
	}

	if _, err := DecodeCursor("!!!"); err == nil {
		t.Fatal("decoded a bad cursor")
	}
}

func TestParseFindMany(t *testing.T) {
	args, err := ParseFindMany(&commonspb.Query{Where: `{"published":true}`, Take: 10})
	if err != nil {
		t.Fatal(err)
	}

	if args.Take != 10 || args.Where["published"] != true {
		t.Fatalf("args = %#v", args)
	}
}
