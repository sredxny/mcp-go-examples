// Package papers searches arXiv and keeps the results on disk.
//
// It is the Go version of the two Python functions of the lesson,
// search_papers and extract_info. They live in their own package because the
// next lessons move them, unchanged, behind an MCP server.
package papers

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultDir is the folder the lesson saves papers in (PAPER_DIR).
	DefaultDir = "papers"
	// DefaultMaxResults is the default of search_papers(max_results=5).
	DefaultMaxResults = 5

	defaultBaseURL = "https://export.arxiv.org/api/query"
	infoFileName   = "papers_info.json"
)

// Info is what is stored about one paper in papers_info.json.
type Info struct {
	Title     string   `json:"title"`
	Authors   []string `json:"authors"`
	Summary   string   `json:"summary"`
	PDFURL    string   `json:"pdf_url"`
	Published string   `json:"published"`
}

// Store searches arXiv and saves what it finds under Dir, one folder per topic.
type Store struct {
	// Dir is the root folder. Each topic gets Dir/<topic>/papers_info.json.
	Dir string
	// BaseURL is the arXiv API endpoint. Tests point it at a local server.
	BaseURL string
	// HTTP is the client used to call arXiv.
	HTTP *http.Client
}

// NewStore returns a Store that saves under dir and calls the real arXiv API.
func NewStore(dir string) *Store {
	return &Store{
		Dir:     dir,
		BaseURL: defaultBaseURL,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Search is search_papers: it asks arXiv for papers about topic, saves their
// details to Dir/<topic>/papers_info.json and returns the paper IDs.
func (s *Store) Search(ctx context.Context, topic string, maxResults int) ([]string, error) {
	if strings.TrimSpace(topic) == "" {
		return nil, errors.New("topic is empty")
	}
	if maxResults <= 0 {
		maxResults = DefaultMaxResults
	}

	entries, err := s.query(ctx, topic, maxResults)
	if err != nil {
		return nil, err
	}

	topicDir := filepath.Join(s.Dir, FolderName(topic))
	if err := os.MkdirAll(topicDir, 0o755); err != nil {
		return nil, fmt.Errorf("create topic folder: %w", err)
	}
	infoPath := filepath.Join(topicDir, infoFileName)

	// Keep what an earlier search of the same topic already saved.
	saved, err := readInfoFile(infoPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if saved == nil {
		saved = map[string]Info{}
	}

	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		id := e.shortID()
		ids = append(ids, id)
		saved[id] = e.info()
	}

	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode papers info: %w", err)
	}
	if err := os.WriteFile(infoPath, data, 0o644); err != nil {
		return nil, fmt.Errorf("save papers info: %w", err)
	}
	return ids, nil
}

// Extract is extract_info: it looks for paperID in every topic folder and
// returns the saved details as JSON text. When nothing is saved for that ID it
// returns a plain sentence saying so, as the lesson does, so the model can
// read it and answer the user.
func (s *Store) Extract(paperID string) (string, error) {
	topics, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("list %s: %w", s.Dir, err)
	}

	for _, topic := range topics {
		if !topic.IsDir() {
			continue
		}
		saved, err := readInfoFile(filepath.Join(s.Dir, topic.Name(), infoFileName))
		if err != nil {
			// A missing or broken file in one topic must not hide the others.
			continue
		}
		info, ok := saved[paperID]
		if !ok {
			continue
		}
		data, err := json.MarshalIndent(info, "", "  ")
		if err != nil {
			return "", fmt.Errorf("encode paper %s: %w", paperID, err)
		}
		return string(data), nil
	}
	return fmt.Sprintf("There's no saved information related to paper %s.", paperID), nil
}

func readInfoFile(path string) (map[string]Info, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var saved map[string]Info
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return saved, nil
}

// feed and entry map the Atom XML that the arXiv API returns. The Python
// lesson uses the "arxiv" package for this; here the standard library is enough.
type feed struct {
	Entries []entry `xml:"entry"`
}

type entry struct {
	ID        string `xml:"id"`
	Title     string `xml:"title"`
	Summary   string `xml:"summary"`
	Published string `xml:"published"`
	Authors   []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Links []struct {
		Href  string `xml:"href,attr"`
		Title string `xml:"title,attr"`
		Type  string `xml:"type,attr"`
	} `xml:"link"`
}

// shortID turns "http://arxiv.org/abs/2301.12345v1" into "2301.12345v1".
func (e entry) shortID() string {
	if _, id, ok := strings.Cut(e.ID, "/abs/"); ok {
		return id
	}
	return e.ID
}

func (e entry) info() Info {
	authors := make([]string, 0, len(e.Authors))
	for _, a := range e.Authors {
		authors = append(authors, strings.TrimSpace(a.Name))
	}

	pdfURL := ""
	for _, l := range e.Links {
		if l.Title == "pdf" || l.Type == "application/pdf" {
			pdfURL = l.Href
			break
		}
	}

	// arXiv sends "2023-01-30T12:00:00Z"; the lesson keeps only the date.
	published, _, _ := strings.Cut(e.Published, "T")

	return Info{
		// Titles and summaries come wrapped over several lines.
		Title:     strings.Join(strings.Fields(e.Title), " "),
		Authors:   authors,
		Summary:   strings.TrimSpace(e.Summary),
		PDFURL:    pdfURL,
		Published: published,
	}
}

func (s *Store) query(ctx context.Context, topic string, maxResults int) ([]entry, error) {
	params := url.Values{}
	params.Set("search_query", "all:"+topic)
	params.Set("start", "0")
	params.Set("max_results", strconv.Itoa(maxResults))
	params.Set("sortBy", "relevance")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("build arXiv request: %w", err)
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call arXiv: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("arXiv answered %s", resp.Status)
	}
	var f feed
	if err := xml.NewDecoder(resp.Body).Decode(&f); err != nil {
		return nil, fmt.Errorf("decode arXiv answer: %w", err)
	}
	return f.Entries, nil
}

// ErrNoTopic is returned by Papers when nothing is saved for a topic.
var ErrNoTopic = errors.New("no papers saved for this topic")

// FolderName turns a topic into the name of its folder under Dir: lower case,
// spaces become "_". Search saves under this name, so "Quantum Physics" and
// "quantum_physics" are the same topic.
func FolderName(topic string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(topic)), " ", "_")
}

// Topics lists the topics that have saved papers, in alphabetical order.
func (s *Store) Topics() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // Nothing was ever searched.
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", s.Dir, err)
	}

	var topics []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.Dir, entry.Name(), infoFileName)); err == nil {
			topics = append(topics, entry.Name())
		}
	}
	return topics, nil // os.ReadDir already returns names sorted.
}

// Papers returns everything saved for one topic, keyed by paper ID. It returns
// ErrNoTopic when the topic has no saved papers.
func (s *Store) Papers(topic string) (map[string]Info, error) {
	folder := FolderName(topic)
	// The topic can come from outside (a resource URI), so it must name one
	// folder directly under Dir and nothing else: no "..", no separators.
	if folder == "" || folder == "." || folder == ".." || strings.ContainsAny(folder, `/\`) {
		return nil, fmt.Errorf("invalid topic %q: %w", topic, ErrNoTopic)
	}

	saved, err := readInfoFile(filepath.Join(s.Dir, folder, infoFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("topic %q: %w", topic, ErrNoTopic)
	}
	if err != nil {
		return nil, err
	}
	return saved, nil
}
