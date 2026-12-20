package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
)

func TestParseQueryRefusesInvalidSearches(t *testing.T) {
	relevanceCursor := encodeCursor("relevance", []any{1.0, 1.7e12, "post:1"})

	for name, test := range map[string]struct {
		request *searchpb.SearchInput
		message string
	}{
		"no query":                 {&searchpb.SearchInput{Query: "   "}, MsgInvalidQuery},
		"a query too long":         {&searchpb.SearchInput{Query: strings.Repeat("é", MaxQueryLength+1)}, MsgInvalidQuery},
		"an unknown type":          {&searchpb.SearchInput{Query: "go", Types: []searchpb.RecordType{searchpb.RecordType_RECORD_TYPE_UNSPECIFIED}}, MsgInvalidType},
		"an author not an id":      {&searchpb.SearchInput{Query: "go", Author: "bob"}, MsgInvalidAuthor},
		"a page too long":          {&searchpb.SearchInput{Query: "go", First: MaxPageSize + 1}, MsgInvalidPageSize},
		"a page of less than none": {&searchpb.SearchInput{Query: "go", First: -1}, MsgInvalidPageSize},
		"a range backwards":        {&searchpb.SearchInput{Query: "go", From: "2026-02-01T00:00:00Z", To: "2026-01-01T00:00:00Z"}, MsgInvalidRange},
		"a date that is not one":   {&searchpb.SearchInput{Query: "go", From: "yesterday"}, MsgInvalidDate},
		"a cursor not base64":      {&searchpb.SearchInput{Query: "go", After: "%%%"}, MsgInvalidCursor},
		"a cursor of another order": {
			&searchpb.SearchInput{Query: "go", Sort: searchpb.SearchSort_SEARCH_SORT_NEWEST, After: relevanceCursor}, MsgInvalidCursor,
		},
		"a cursor of other values": {&searchpb.SearchInput{Query: "go", After: encodeCursor("relevance", []any{"1", 2.0, "post:1"})}, MsgInvalidCursor},
		"a cursor too short":       {&searchpb.SearchInput{Query: "go", After: encodeCursor("relevance", []any{1.0, "post:1"})}, MsgInvalidCursor},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseQuery(test.request)

			if status.Code(err) != codes.InvalidArgument || status.Convert(err).Message() != test.message {
				t.Fatalf("parseQuery error = %v, want INVALID_ARGUMENT %q", err, test.message)
			}
		})
	}
}

func TestParseQueryReadsASearch(t *testing.T) {
	q, err := parseQuery(&searchpb.SearchInput{
		Query: "  " + strings.Repeat("é", MaxQueryLength) + " ",
		Types: []searchpb.RecordType{searchpb.RecordType_RECORD_TYPE_POST, searchpb.RecordType_RECORD_TYPE_USER},
		From:  "2026-01-01T00:00:00.000Z",
		Sort:  searchpb.SearchSort_SEARCH_SORT_NEWEST,
		After: encodeCursor("newest", []any{1.7e12, "user:1"}),
	})
	if err != nil {
		t.Fatalf("parseQuery error = %v", err)
	}

	want := &query{
		text: strings.Repeat("é", MaxQueryLength), types: []string{"post", "user"}, from: q.from, newest: true,
		size: DefaultPageSize, after: []any{1.7e12, "user:1"},
	}
	if !reflect.DeepEqual(q, want) {
		t.Fatalf("parseQuery = %+v, want %+v", q, want)
	}

	if !q.from.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("from = %v, want 2026-01-01", q.from)
	}
}

func TestBodyFindsDraftsForTheirOwnerOnly(t *testing.T) {
	visitor := mustJSON(t, clauses(t, &query{text: "go", size: 20})["query"])
	contains(t, visitor, `{"bool":{"minimum_should_match":1,"should":[{"term":{"draft":false}}]}}`)

	owner := mustJSON(t, clauses(t, &query{text: "go", size: 20, viewer: "u1"})["query"])
	contains(t, owner, `{"bool":{"minimum_should_match":1,"should":[{"term":{"draft":false}},{"term":{"owner":"u1"}}]}}`)
}

func TestBodyForgivesTyposOnlyInPlainQueries(t *testing.T) {
	plain := mustJSON(t, clauses(t, &query{text: "opensaerch tutorial", size: 20})["query"])
	contains(t, plain, `"fuzziness":"AUTO"`)
	contains(t, plain, `"type":"bool_prefix"`)
	contains(t, plain, `"quote_field_suffix":".exact"`)

	for _, text := range []string{`"exact phrase"`, "go -java", "go | rust", "open*"} {
		written := mustJSON(t, clauses(t, &query{text: text, size: 20})["query"])
		if strings.Contains(written, "fuzziness") || strings.Contains(written, "bool_prefix") {
			t.Errorf("the search of %q forgives typos, want it as written", text)
		}
	}

	// A word with a hyphen inside is not an exclusion
	if hasOperators("e-mail address") {
		t.Error(`hasOperators("e-mail address") = true, want false`)
	}
}

func TestBodyFiltersAndSorts(t *testing.T) {
	from, to := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	body := clauses(t, &query{text: "go", size: 10, types: []string{"comment"}, author: "a1", from: &from, to: &to, after: []any{3.5, 1.7e12, "comment:9"}})

	filters := mustJSON(t, body["query"])
	contains(t, filters, `{"terms":{"type":["comment"]}}`)
	contains(t, filters, `{"term":{"author":"a1"}}`)
	contains(t, filters, `{"range":{"createdAt":{"gte":"2026-01-01T00:00:00Z","lt":"2026-02-01T00:00:00Z"}}}`)
	equal(t, mustJSON(t, body["sort"]), `[{"_score":"desc"},{"createdAt":"desc"},{"key":"asc"}]`)
	equal(t, mustJSON(t, body["search_after"]), `[3.5,1700000000000,"comment:9"]`)
	equal(t, mustJSON(t, body["size"]), "11")

	newest := clauses(t, &query{text: "go", size: 10, newest: true})
	equal(t, mustJSON(t, newest["sort"]), `[{"createdAt":"desc"},{"key":"asc"}]`)

	if _, paged := newest["search_after"]; paged {
		t.Error("a first page has search_after")
	}
}

func TestHighlightParts(t *testing.T) {
	parts := highlightParts("Learn \u0001Go\u0002 and \u0001open\u0002\u0001search\u0002 today")

	texts := make([]string, len(parts))
	for i, part := range parts {
		texts[i] = part.GetText()

		if part.GetMatch() != (i%2 == 1) {
			t.Errorf("part %q match = %t", part.GetText(), part.GetMatch())
		}
	}

	equal(t, strings.Join(texts, "|"), "Learn |Go| and |opensearch| today")
	equal(t, highlightParts("plain")[0].GetText(), "plain")
}

func TestResponsePages(t *testing.T) {
	q := &query{text: "go", size: 2}
	result := &searchResponse{}
	result.Hits.Total.Value = 7

	for i, id := range []string{"a", "b", "c"} {
		score := float64(3 - i)
		result.Hits.Hits = append(result.Hits.Hits, searchHit{
			Score:     &score,
			Source:    hitSource{Type: "post", ID: id},
			Sort:      []any{score, 1.7e12, "post:" + id},
			Highlight: map[string][]string{"body": {"\u0001go\u0002"}, "title": {"Go"}},
		})
	}

	response := q.response(result)

	if len(response.GetHits()) != 2 || response.GetTotalCount() != 7 || !response.GetHasNextPage() {
		t.Fatalf("response = %v, want 2 hits of 7, and a next page", response)
	}

	first := response.GetHits()[0]
	if first.GetType() != searchpb.RecordType_RECORD_TYPE_POST || first.GetId() != "a" || first.GetScore() != 3 {
		t.Fatalf("first hit = %v, want post a, scored 3", first)
	}

	equal(t, first.GetHighlights()[0].GetField()+","+first.GetHighlights()[1].GetField(), "title,body")

	after, err := decodeCursor(response.GetHits()[1].GetCursor(), "relevance")
	if err != nil || !reflect.DeepEqual(after, []any{2.0, 1.7e12, "post:b"}) {
		t.Fatalf("the last hit's cursor = %v (%v), want the sort values of b", after, err)
	}

	result.Hits.Hits = result.Hits.Hits[:2]
	if q.response(result).GetHasNextPage() {
		t.Fatal("a last page has a next page")
	}
}

func TestToDocumentTakesOutHighlightMarks(t *testing.T) {
	doc := toDocument(&searchpb.SearchDocument{
		Type: searchpb.RecordType_RECORD_TYPE_COMMENT, Id: "c1", Author: "u1", Post: "p1", Draft: true, Owner: "u2",
		CreatedAt: "2026-03-04T05:06:07.000Z", Text: "fake \u0001match\u0002",
	})

	want := document{
		Type: "comment", ID: "c1", Key: "comment:c1", Author: "u1", Post: "p1", Owner: "u2", Draft: true,
		CreatedAt: "2026-03-04T05:06:07.000Z", Text: "fake  match ",
	}
	if doc != want {
		t.Fatalf("toDocument = %+v, want %+v", doc, want)
	}
}

// clauses are the parts of a search body, as OpenSearch reads them back from JSON.
func clauses(t *testing.T, q *query) map[string]any {
	t.Helper()

	var decoded map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, q.body())), &decoded); err != nil {
		t.Fatal(err)
	}

	return decoded
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(encoded)
}

func contains(t *testing.T, text, part string) {
	t.Helper()

	if !strings.Contains(text, part) {
		t.Errorf("%s\ndoes not contain\n%s", text, part)
	}
}

func equal(t *testing.T, got, want string) {
	t.Helper()

	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
