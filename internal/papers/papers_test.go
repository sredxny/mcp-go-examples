package papers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const atomFixture = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2301.00001v2</id>
    <published>2023-01-02T10:00:00Z</published>
    <title>A Paper
  About Physics</title>
    <summary>  First summary.
</summary>
    <author><name>Ada Lovelace</name></author>
    <author><name>Alan Turing</name></author>
    <link href="http://arxiv.org/abs/2301.00001v2" rel="alternate" type="text/html"/>
    <link title="pdf" href="http://arxiv.org/pdf/2301.00001v2" rel="related" type="application/pdf"/>
  </entry>
  <entry>
    <id>http://arxiv.org/abs/2302.00002v1</id>
    <published>2023-02-03T10:00:00Z</published>
    <title>Second Paper</title>
    <summary>Second summary.</summary>
    <author><name>Grace Hopper</name></author>
    <link title="pdf" href="http://arxiv.org/pdf/2302.00002v1" rel="related" type="application/pdf"/>
  </entry>
</feed>`

func newTestStore(t *testing.T, status int, body string) (*Store, *http.Request) {
	t.Helper()
	var got http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	store := NewStore(t.TempDir())
	store.BaseURL = srv.URL
	return store, &got
}

func TestSearchSavesPapersAndReturnsIDs(t *testing.T) {
	store, got := newTestStore(t, http.StatusOK, atomFixture)

	ids, err := store.Search(context.Background(), "Quantum Physics", 2)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	wantIDs := []string{"2301.00001v2", "2302.00002v1"}
	if !reflect.DeepEqual(ids, wantIDs) {
		t.Errorf("ids = %v, want %v", ids, wantIDs)
	}
	if q := got.URL.Query(); q.Get("search_query") != "all:Quantum Physics" || q.Get("max_results") != "2" {
		t.Errorf("unexpected arXiv query: %v", q)
	}

	data, err := os.ReadFile(filepath.Join(store.Dir, "quantum_physics", "papers_info.json"))
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	var saved map[string]Info
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("decode saved file: %v", err)
	}
	want := Info{
		Title:     "A Paper About Physics",
		Authors:   []string{"Ada Lovelace", "Alan Turing"},
		Summary:   "First summary.",
		PDFURL:    "http://arxiv.org/pdf/2301.00001v2",
		Published: "2023-01-02",
	}
	if !reflect.DeepEqual(saved["2301.00001v2"], want) {
		t.Errorf("saved info = %+v, want %+v", saved["2301.00001v2"], want)
	}
}

func TestSearchKeepsEarlierResults(t *testing.T) {
	store, _ := newTestStore(t, http.StatusOK, atomFixture)
	topicDir := filepath.Join(store.Dir, "physics")
	if err := os.MkdirAll(topicDir, 0o755); err != nil {
		t.Fatal(err)
	}
	earlier := `{"1111.11111v1": {"title": "Earlier"}}`
	if err := os.WriteFile(filepath.Join(topicDir, "papers_info.json"), []byte(earlier), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Search(context.Background(), "physics", 0); err != nil {
		t.Fatalf("Search: %v", err)
	}

	saved, err := readInfoFile(filepath.Join(topicDir, "papers_info.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 3 || saved["1111.11111v1"].Title != "Earlier" {
		t.Errorf("earlier paper was lost: %v", saved)
	}
}

func TestSearchErrors(t *testing.T) {
	tests := []struct {
		name   string
		topic  string
		status int
		body   string
	}{
		{name: "empty topic", topic: "  ", status: http.StatusOK, body: atomFixture},
		{name: "arXiv error status", topic: "physics", status: http.StatusInternalServerError},
		{name: "broken XML", topic: "physics", status: http.StatusOK, body: "<feed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, _ := newTestStore(t, tt.status, tt.body)
			if _, err := store.Search(context.Background(), tt.topic, 5); err == nil {
				t.Error("Search returned no error")
			}
		})
	}
}

func TestExtract(t *testing.T) {
	store, _ := newTestStore(t, http.StatusOK, atomFixture)
	if _, err := store.Search(context.Background(), "physics", 5); err != nil {
		t.Fatalf("Search: %v", err)
	}
	// A broken file in another topic must not stop the lookup.
	brokenDir := filepath.Join(store.Dir, "aaa_broken")
	if err := os.MkdirAll(brokenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brokenDir, "papers_info.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		paperID string
		want    string
	}{
		{name: "saved paper", paperID: "2302.00002v1", want: `"title": "Second Paper"`},
		{name: "unknown paper", paperID: "9999.99999", want: "There's no saved information related to paper 9999.99999."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.Extract(tt.paperID)
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("Extract = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestExtractWithoutPapersFolder(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "missing"))
	got, err := store.Extract("1234.56789")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(got, "no saved information") {
		t.Errorf("Extract = %q", got)
	}
}

func TestTopics(t *testing.T) {
	store, _ := newTestStore(t, http.StatusOK, atomFixture)

	topics, err := store.Topics()
	if err != nil || len(topics) != 0 {
		t.Fatalf("Topics before any search = %v, %v; want none", topics, err)
	}

	for _, topic := range []string{"Physics", "applied math"} {
		if _, err := store.Search(context.Background(), topic, 1); err != nil {
			t.Fatalf("Search: %v", err)
		}
	}
	// A folder without papers_info.json and a loose file are not topics.
	if err := os.MkdirAll(filepath.Join(store.Dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	topics, err = store.Topics()
	if err != nil {
		t.Fatalf("Topics: %v", err)
	}
	if want := []string{"applied_math", "physics"}; !reflect.DeepEqual(topics, want) {
		t.Errorf("Topics = %v, want %v", topics, want)
	}
}

func TestTopicsWithoutPapersFolder(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "missing"))
	topics, err := store.Topics()
	if err != nil || len(topics) != 0 {
		t.Errorf("Topics = %v, %v; want none and no error", topics, err)
	}
}

func TestPapers(t *testing.T) {
	store, _ := newTestStore(t, http.StatusOK, atomFixture)
	if _, err := store.Search(context.Background(), "Quantum Physics", 2); err != nil {
		t.Fatalf("Search: %v", err)
	}
	// A file outside the papers folder that a path trick could reach.
	outside := filepath.Join(filepath.Dir(store.Dir), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "papers_info.json"), []byte(`{"x":{"title":"secret"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		topic     string
		wantCount int
		wantErr   bool
	}{
		{name: "folder name", topic: "quantum_physics", wantCount: 2},
		{name: "topic as typed", topic: "Quantum Physics", wantCount: 2},
		{name: "unknown topic", topic: "biology", wantErr: true},
		{name: "empty topic", topic: " ", wantErr: true},
		{name: "parent folder", topic: "..", wantErr: true},
		{name: "path outside the papers folder", topic: "../outside", wantErr: true},
		{name: "nested path", topic: "quantum_physics/..", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.Papers(tt.topic)
			if tt.wantErr {
				if !errors.Is(err, ErrNoTopic) {
					t.Errorf("err = %v, want ErrNoTopic (got %d papers)", err, len(got))
				}
				return
			}
			if err != nil || len(got) != tt.wantCount {
				t.Errorf("Papers = %d papers, %v; want %d", len(got), err, tt.wantCount)
			}
		})
	}
}
