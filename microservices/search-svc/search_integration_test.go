//go:build integration

// These tests run search-svc against a real OpenSearch (TEST_OPENSEARCH_URL, such as http://localhost:9200), with
// feeds that keep their records in memory. The services' own feeds, with their triggers, are covered end to end
// (api-gateway/e2e).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
)

const (
	post    = searchpb.RecordType_RECORD_TYPE_POST
	comment = searchpb.RecordType_RECORD_TYPE_COMMENT
	user    = searchpb.RecordType_RECORD_TYPE_USER
)

// feed is a search feed whose records are in memory: each change is queued, as a service's trigger queues it.
type feed struct {
	searchpb.SearchFeedServiceClient

	mu      sync.Mutex
	last    int64
	records map[string]*searchpb.SearchDocument
	created []string
	queue   []*searchpb.SearchChange
}

func newFeed() *feed { return &feed{records: map[string]*searchpb.SearchDocument{}} }

func (f *feed) queueChange(id string) {
	f.last++
	f.queue = append(f.queue, &searchpb.SearchChange{Sequence: f.last, Id: id})
}

func (f *feed) put(document *searchpb.SearchDocument) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, exists := f.records[document.GetId()]; !exists {
		f.created = append(f.created, document.GetId())
	}

	f.records[document.GetId()] = document
	f.queueChange(document.GetId())
}

func (f *feed) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	delete(f.records, id)
	f.queueChange(id)
}

func (f *feed) ListChanges(_ context.Context, input *searchpb.ListChangesInput, _ ...grpc.CallOption) (*searchpb.ListChangesPayload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	changes := make([]*searchpb.SearchChange, 0, len(f.queue))

	for _, queued := range f.queue[:min(len(f.queue), int(input.GetPageSize()))] {
		change := &searchpb.SearchChange{Sequence: queued.GetSequence(), Id: queued.GetId()}
		if record, exists := f.records[queued.GetId()]; exists {
			change.Document = proto.Clone(record).(*searchpb.SearchDocument)
		}

		changes = append(changes, change)
	}

	return &searchpb.ListChangesPayload{Changes: changes}, nil
}

func (f *feed) AckChanges(_ context.Context, input *searchpb.AckChangesInput, _ ...grpc.CallOption) (*searchpb.AckChangesPayload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.queue = slices.DeleteFunc(f.queue, func(change *searchpb.SearchChange) bool {
		return slices.Contains(input.GetSequences(), change.GetSequence())
	})

	return &searchpb.AckChangesPayload{}, nil
}

func (f *feed) QueueReindex(context.Context, *searchpb.QueueReindexInput, ...grpc.CallOption) (*searchpb.QueueReindexPayload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	last := int64(0)

	for _, id := range f.created {
		if _, exists := f.records[id]; exists {
			f.queueChange(id)
			last = f.last
		}
	}

	return &searchpb.QueueReindexPayload{LastSequence: last}, nil
}

// blog is three feeds, and a search-svc over a test index of its own.
type blog struct {
	feeds  map[searchpb.RecordType]*feed
	server *Server
	index  *Index
	run    func()
	ids    int
}

func setup(t *testing.T) *blog {
	t.Helper()

	url := os.Getenv("TEST_OPENSEARCH_URL")
	if url == "" {
		t.Skip("TEST_OPENSEARCH_URL is not set")
	}

	openSearch, err := NewOpenSearch(OpenSearchConfig{URL: url})
	if err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(testWriter{t}, &slog.HandlerOptions{Level: slog.LevelWarn}))
	index := NewIndex(openSearch, fmt.Sprintf("test-%d", time.Now().UnixNano()), logger)

	t.Cleanup(func() {
		_ = openSearch.do(context.Background(), "indices.delete", index.Alias, http.MethodDelete, "/"+index.Alias+"-v*", nil, nil)
	})

	b := &blog{feeds: map[searchpb.RecordType]*feed{post: newFeed(), comment: newFeed(), user: newFeed()}, server: NewServer(index), index: index}

	feeds := make([]Feed, 0, len(b.feeds))
	for recordType, feed := range b.feeds {
		feeds = append(feeds, Feed{Type: recordType, Client: feed})
	}

	indexer := NewIndexer(index, feeds, logger, 50*time.Millisecond)

	b.run = func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		go func() {
			defer close(done)

			if err := indexer.Run(ctx); err != nil {
				t.Error(err)
			}
		}()

		t.Cleanup(func() {
			cancel()
			<-done
		})
	}

	return b
}

func (b *blog) id() string {
	b.ids++

	return fmt.Sprintf("00000000-0000-4000-8000-%012d", b.ids)
}

func (b *blog) user(name string) *searchpb.SearchDocument {
	document := &searchpb.SearchDocument{Type: user, Id: b.id(), CreatedAt: now(), Name: name}
	b.feeds[user].put(document)

	return document
}

func (b *blog) post(author *searchpb.SearchDocument, title, body string, published bool) *searchpb.SearchDocument {
	document := &searchpb.SearchDocument{
		Type: post, Id: b.id(), Author: author.GetId(), CreatedAt: now(), Draft: !published, Owner: author.GetId(), Title: title, Body: body,
	}
	b.feeds[post].put(document)

	return document
}

func (b *blog) comment(author, on *searchpb.SearchDocument, text string) *searchpb.SearchDocument {
	document := &searchpb.SearchDocument{
		Type: comment, Id: b.id(), Author: author.GetId(), Post: on.GetId(), CreatedAt: now(), Draft: on.GetDraft(), Owner: on.GetOwner(), Text: text,
	}
	b.feeds[comment].put(document)

	return document
}

// now is a creation time, a millisecond after the previous one, so that the newest first order is certain.
var clock = time.Now()

func now() string {
	clock = clock.Add(time.Millisecond)

	return clock.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// testWriter writes the logs of search-svc to the test's.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))

	return len(p), nil
}

// found is the type:id of the records a search finds.
func (b *blog) found(input *searchpb.SearchInput) ([]string, error) {
	payload, err := b.server.Search(context.Background(), input)

	found := make([]string, len(payload.GetHits()))
	for i, hit := range payload.GetHits() {
		found[i] = documentID(hit.GetType(), hit.GetId())
	}

	return found, err
}

// eventually waits until a search finds want, in order, as the indexer catches up (the index may not even exist at
// first).
func (b *blog) eventually(t *testing.T, input *searchpb.SearchInput, want ...*searchpb.SearchDocument) {
	t.Helper()

	keys := make([]string, len(want))
	for i, document := range want {
		keys[i] = documentID(document.GetType(), document.GetId())
	}

	var (
		found []string
		err   error
	)

	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if found, err = b.found(input); err == nil && slices.Equal(found, keys) {
			return
		}
	}

	t.Fatalf("%q found %v (%v), want %v", input.GetQuery(), found, err, keys)
}

func texts(parts []*searchpb.HighlightPart) []string {
	result := make([]string, len(parts))
	for i, part := range parts {
		result[i] = part.GetText()
	}

	return result
}

func TestSearchIntegration(t *testing.T) {
	b := setup(t)
	b.run()

	ada, grace := b.user("Ada Lovelace"), b.user("Grace Hopper")
	guide := b.post(ada, "Learning OpenSearch", "A gentle tour of the search engine, from analyzers to relevance.", true)
	secret := b.post(ada, "Secret plans", "Nobody else may read the analytical engine plans.", false)
	praise := b.comment(grace, guide, "Great introduction to search engines!")
	note := b.comment(ada, secret, "A note on the secret engine")

	t.Run("finds posts by their words, forgiving typos and finishing the last word", func(t *testing.T) {
		b.eventually(t, &searchpb.SearchInput{Query: "opensearch"}, guide)
		b.eventually(t, &searchpb.SearchInput{Query: "opensaerch"}, guide)
		b.eventually(t, &searchpb.SearchInput{Query: "learning opens"}, guide)
	})

	t.Run("finds exact phrases only as written", func(t *testing.T) {
		b.eventually(t, &searchpb.SearchInput{Query: `"great introduction"`}, praise)
		b.eventually(t, &searchpb.SearchInput{Query: `"introduction great"`})
	})

	t.Run("finds users by name", func(t *testing.T) {
		b.eventually(t, &searchpb.SearchInput{Query: "grace"}, grace)
	})

	t.Run("finds drafts and their comments for their author only", func(t *testing.T) {
		b.eventually(t, &searchpb.SearchInput{Query: "secret"})
		b.eventually(t, &searchpb.SearchInput{Query: "secret", Viewer: grace.GetId()})
		b.eventually(t, &searchpb.SearchInput{Query: "secret", Viewer: ada.GetId(), Sort: searchpb.SearchSort_SEARCH_SORT_NEWEST}, note, secret)
	})

	t.Run("filters by type, author and date", func(t *testing.T) {
		b.eventually(t, &searchpb.SearchInput{Query: "engine", Types: []searchpb.RecordType{comment}}, praise)
		b.eventually(t, &searchpb.SearchInput{Query: "engine", Author: ada.GetId()}, guide)
		b.eventually(t, &searchpb.SearchInput{Query: "engine", From: praise.GetCreatedAt()}, praise)
		b.eventually(t, &searchpb.SearchInput{Query: "engine", To: praise.GetCreatedAt()}, guide)
	})

	t.Run("highlights the matches", func(t *testing.T) {
		payload, err := b.server.Search(context.Background(), &searchpb.SearchInput{Query: "opensearch tour"})
		if err != nil || len(payload.GetHits()) != 1 {
			t.Fatalf("search = %v (%v), want one hit", payload, err)
		}

		highlights := payload.GetHits()[0].GetHighlights()
		if len(highlights) != 2 || highlights[0].GetField() != "title" || highlights[1].GetField() != "body" {
			t.Fatalf("highlights = %v, want the title and the body", highlights)
		}

		if title := texts(highlights[0].GetParts()); !slices.Equal(title, []string{"Learning ", "OpenSearch"}) || !highlights[0].GetParts()[1].GetMatch() {
			t.Errorf("the title's parts = %q, want OpenSearch matched", title)
		}

		if body := texts(highlights[1].GetParts()); !slices.Contains(body, "tour") {
			t.Errorf("the body's parts = %q, want tour matched", body)
		}
	})

	t.Run("pages with cursors", func(t *testing.T) {
		first, err := b.server.Search(context.Background(), &searchpb.SearchInput{Query: "search", First: 1})
		if err != nil || len(first.GetHits()) != 1 || first.GetTotalCount() != 2 || !first.GetHasNextPage() {
			t.Fatalf("first page = %v (%v), want one hit of two, and a next page", first, err)
		}

		second, err := b.server.Search(context.Background(), &searchpb.SearchInput{Query: "search", First: 1, After: first.GetHits()[0].GetCursor()})
		if err != nil || len(second.GetHits()) != 1 || second.GetHasNextPage() {
			t.Fatalf("second page = %v (%v), want the last hit", second, err)
		}

		pages := []string{first.GetHits()[0].GetId(), second.GetHits()[0].GetId()}
		slices.Sort(pages)

		if !slices.Equal(pages, []string{guide.GetId(), praise.GetId()}) {
			t.Fatalf("the pages found %v, want the guide and its comment", pages)
		}
	})

	t.Run("follows edits, unpublishing and deletes", func(t *testing.T) {
		edited := proto.Clone(guide).(*searchpb.SearchDocument)
		edited.Title = "Mastering OpenSearch"
		b.feeds[post].put(edited)
		b.eventually(t, &searchpb.SearchInput{Query: "mastering"}, guide)
		b.eventually(t, &searchpb.SearchInput{Query: "learning"})

		hidden := proto.Clone(praise).(*searchpb.SearchDocument)
		hidden.Draft = true
		b.feeds[comment].put(hidden)
		b.eventually(t, &searchpb.SearchInput{Query: "introduction"})
		b.eventually(t, &searchpb.SearchInput{Query: "introduction", Viewer: ada.GetId()}, praise)

		b.feeds[user].remove(grace.GetId())
		b.eventually(t, &searchpb.SearchInput{Query: "hopper"})
	})
}

func TestSearchFillsANewIndexVersionAndSwapsToIt(t *testing.T) {
	b := setup(t)

	// Records from before search-svc, and an index of an older version that searches use meanwhile
	ada := b.user("Ada Lovelace")
	guide := b.post(ada, "Analytical engines", "Notes on the engine.", true)

	for _, feed := range b.feeds {
		feed.queue = nil
	}

	ctx := context.Background()
	old := b.index.Alias + "-v0"

	if err := b.index.OpenSearch.create(ctx, old, definition); err != nil {
		t.Fatal(err)
	}

	if err := b.index.OpenSearch.updateAliases(ctx, moveAlias(b.index.Alias, nil, old)...); err != nil {
		t.Fatal(err)
	}

	b.run()

	b.eventually(t, &searchpb.SearchInput{Query: "analytical"}, guide)
	b.eventually(t, &searchpb.SearchInput{Query: "lovelace"}, ada)

	if aliased, err := b.index.OpenSearch.aliased(ctx, b.index.Alias); err != nil || !slices.Equal(aliased, []string{b.index.Name}) {
		t.Fatalf("the read alias is on %v (%v), want %s", aliased, err, b.index.Name)
	}

	// Deleted last, a moment after searches use the new version
	exists, err := b.index.OpenSearch.exists(ctx, old)
	for deadline := time.Now().Add(10 * time.Second); exists && err == nil && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)

		exists, err = b.index.OpenSearch.exists(ctx, old)
	}

	if err != nil || exists {
		t.Fatalf("the old version exists = %t (%v), want it deleted", exists, err)
	}

	// An index deleted under search-svc is created and filled again
	if err := b.index.OpenSearch.delete(ctx, b.index.Name); err != nil {
		t.Fatal(err)
	}

	difference := b.post(ada, "Difference engines", "More notes.", true)
	b.eventually(t, &searchpb.SearchInput{Query: "engines", Sort: searchpb.SearchSort_SEARCH_SORT_NEWEST}, difference, guide)
}

// A version whose read alias moved to it before every record was queued (a service down when search-svc started) is
// filled again at the next start.
func TestSearchFinishesAFillThatStopped(t *testing.T) {
	b := setup(t)

	ada := b.user("Ada Lovelace")
	guide := b.post(ada, "Analytical engines", "Notes on the engine.", true)

	for _, feed := range b.feeds {
		feed.queue = nil
	}

	ctx := context.Background()
	if err := b.index.OpenSearch.create(ctx, b.index.Name, definition); err != nil {
		t.Fatal(err)
	}

	aliases := append(moveAlias(b.index.Alias, nil, b.index.Name), moveAlias(b.index.WriteAlias, nil, b.index.Name)...)
	if err := b.index.OpenSearch.updateAliases(ctx, aliases...); err != nil {
		t.Fatal(err)
	}

	b.run()

	b.eventually(t, &searchpb.SearchInput{Query: "analytical"}, guide)
	b.eventually(t, &searchpb.SearchInput{Query: "lovelace"}, ada)

	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if filled, err := b.index.OpenSearch.filled(ctx, b.index.Name); err == nil && filled {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the version is not marked filled once every record is in (%v)", err)
		}
	}
}

func TestSearchIsUnavailableWithoutOpenSearch(t *testing.T) {
	openSearch, err := NewOpenSearch(OpenSearchConfig{URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = NewServer(NewIndex(openSearch, "blog-search", slog.New(slog.DiscardHandler))).Search(context.Background(), &searchpb.SearchInput{Query: "go"})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("search error = %v, want UNAVAILABLE", err)
	}
}
