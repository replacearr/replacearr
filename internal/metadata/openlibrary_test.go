package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchBooks(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/search.json" && r.URL.Query().Get("q") == "dune":
			_, _ = w.Write([]byte(`{
				"docs": [{
					"key": "/works/OL893415W",
					"title": "Dune",
					"author_name": ["Frank Herbert"],
					"first_publish_year": 1965,
					"cover_i": 8259443,
					"number_of_pages_median": 412,
					"subject": ["s1","s2","s3","s4","s5","s6","s7","s8","s9","s10"]
				}]
			}`))
		case r.URL.Path == "/search.json" && r.URL.Query().Get("q") == "fail":
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Path == "/works/tt1234567.json":
			_, _ = w.Write([]byte(`{
				"key": "/works/tt1234567",
				"title": "Prefixed Work",
				"description": "Plain string description",
				"covers": [12345],
				"subjects": ["a","b","c","d","e","f","g","h","i","j","k","l","m"],
				"first_publish_date": "1965",
				"authors": [{"author": {"key": "/authors/OL79034A"}}]
			}`))
		case r.URL.Path == "/works/tt9999999.json":
			http.NotFound(w, r)
		case r.URL.Path == "/works/tt8888888.json":
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/authors/OL79034A.json":
			_, _ = w.Write([]byte(`{
				"key": "/authors/OL79034A",
				"name": "Frank Herbert",
				"bio": {"value": "Sci-fi author"},
				"photos": [555],
				"death_date": "1986"
			}`))
		case r.URL.Path == "/works/tt1234567/editions.json":
			_, _ = w.Write([]byte(`{
				"entries": [{
					"key": "/books/OL1M",
					"title": "",
					"isbn_13": ["9780441172719"],
					"isbn_10": ["0441172717"],
					"publishers": ["Ace"],
					"publish_date": "1990",
					"number_of_pages": 535,
					"languages": [{"key": "/languages/eng"}],
					"covers": [777]
				}]
			}`))
		case r.URL.Path == "/isbn/9780441172719.json":
			_, _ = w.Write([]byte(`{"key": "/books/OL1M", "title": "Dune", "number_of_pages": 535}`))
		case r.URL.Path == "/search.json" && r.URL.Query().Get("isbn") == "9780441172719":
			_, _ = w.Write([]byte(`{"docs": [{"key": "/works/tt1234567"}]}`))
		case r.URL.Path == "/isbn/0000000000.json":
			http.NotFound(w, r)
		case r.URL.Path == "/isbn/1111111111.json":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithOpenLibraryBase(ts.URL), WithHTTPClient(ts.Client()))

	// Empty term.
	books, err := svc.SearchBooks(context.Background(), "  ")
	if err != nil || len(books) != 0 {
		t.Fatalf("empty SearchBooks: %v %+v", err, books)
	}

	// Free-text search.
	books, err = svc.SearchBooks(context.Background(), "dune")
	if err != nil || len(books) != 1 {
		t.Fatalf("dune search: %v %+v", err, books)
	}
	if books[0].Title != "Dune" || books[0].ReleaseDate != "1965" || books[0].Overview != "by Frank Herbert" {
		t.Fatalf("unexpected book: %+v", books[0])
	}
	if len(books[0].Genres) != 8 || len(books[0].Images) != 1 {
		t.Fatalf("genres=%d images=%d", len(books[0].Genres), len(books[0].Images))
	}

	// Free-text error.
	if _, err := svc.SearchBooks(context.Background(), "fail"); err == nil {
		t.Fatal("expected error for fail query")
	}

	// Prefixed ol: found, 404, 502.
	books, err = svc.SearchBooks(context.Background(), "ol:tt1234567")
	if err != nil || len(books) != 1 || books[0].Title != "Prefixed Work" || len(books[0].Genres) != 12 {
		t.Fatalf("ol prefix found: %v %+v", err, books)
	}
	books, err = svc.SearchBooks(context.Background(), "openlibrary:tt9999999")
	if err != nil || len(books) != 0 {
		t.Fatalf("ol prefix 404: %v %+v", err, books)
	}
	if _, err := svc.SearchBooks(context.Background(), "ol:tt8888888"); err == nil {
		t.Fatal("expected error for ol:tt8888888")
	}

	// ISBN found, 404, 500.
	books, err = svc.SearchBooks(context.Background(), "978-0-441-17271-9")
	if err != nil || len(books) != 1 || books[0].Title != "Prefixed Work" {
		t.Fatalf("isbn found: %v %+v", err, books)
	}
	books, err = svc.SearchBooks(context.Background(), "isbn:0000000000")
	if err != nil || len(books) != 0 {
		t.Fatalf("isbn 404: %v %+v", err, books)
	}
	if _, err := svc.SearchBooks(context.Background(), "isbn:1111111111"); err == nil {
		t.Fatal("expected error for isbn 500")
	}
}

func TestSearchAuthors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/authors/tt1234567.json":
			_, _ = w.Write([]byte(`{"key": "/authors/tt1234567", "name": "Ursula K. Le Guin", "bio": "Author bio"}`))
		case r.URL.Path == "/authors/tt9999999.json":
			http.NotFound(w, r)
		case r.URL.Path == "/authors/tt8888888.json":
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Path == "/search/authors.json" && r.URL.Query().Get("q") == "fail":
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/search/authors.json":
			_, _ = w.Write([]byte(`{
				"docs": [
					{"key": "/authors/OL1A", "name": "Author One"},
					{"key": "OL2A", "name": "Author Two"},
					{"key": "/custom/OL3A", "name": "Author Three"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithOpenLibraryBase(ts.URL), WithHTTPClient(ts.Client()))

	// Empty term.
	authors, err := svc.SearchAuthors(context.Background(), "")
	if err != nil || len(authors) != 0 {
		t.Fatalf("empty SearchAuthors: %v %+v", err, authors)
	}

	// ol: prefix found, 404, 500.
	authors, err = svc.SearchAuthors(context.Background(), "ol:tt1234567")
	if err != nil || len(authors) != 1 || authors[0].Title != "Ursula K. Le Guin" || authors[0].Overview != "Author bio" {
		t.Fatalf("ol author found: %v %+v", err, authors)
	}
	authors, err = svc.SearchAuthors(context.Background(), "openlibrary:tt9999999")
	if err != nil || len(authors) != 0 {
		t.Fatalf("ol author 404: %v %+v", err, authors)
	}
	if _, err := svc.SearchAuthors(context.Background(), "ol:tt8888888"); err == nil {
		t.Fatal("expected error for ol author 500")
	}

	// Free-text author search with varied key formats.
	authors, err = svc.SearchAuthors(context.Background(), "herbert")
	if err != nil || len(authors) != 3 {
		t.Fatalf("author search: %v %+v", err, authors)
	}
	if authors[0].ForeignAuthorID != "/authors/OL1A" ||
		authors[1].ForeignAuthorID != "/authors/OL2A" ||
		authors[2].ForeignAuthorID != "/custom/OL3A" {
		t.Fatalf("unexpected author keys: %+v", authors)
	}

	// Free-text error.
	if _, err := svc.SearchAuthors(context.Background(), "fail"); err == nil {
		t.Fatal("expected error for author search fail")
	}
}

func TestGetBookAndAuthorEdgeCases(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/authors/OL_EMPTY.json":
			_, _ = w.Write([]byte(`{}`))
		case "/works/OL_EMPTY.json":
			_, _ = w.Write([]byte(`{}`))
		case "/works/OL_MISSING_AUTHOR.json":
			_, _ = w.Write([]byte(`{
				"key": "/works/OL_MISSING_AUTHOR",
				"title": "Orphan Work",
				"description": {"value": "Map description"},
				"authors": [{"author": {"key": "/authors/OL_404"}}]
			}`))
		case "/works/OL_NO_AUTHOR.json":
			_, _ = w.Write([]byte(`{
				"key": "/works/OL_NO_AUTHOR",
				"title": "No Author Work"
			}`))
		case "/works/OL_MISSING_AUTHOR/editions.json":
			w.WriteHeader(http.StatusInternalServerError)
		case "/works/OL_NO_AUTHOR/editions.json":
			_, _ = w.Write([]byte(`{"entries": [{"key": "OL99M", "title": "Named Edition"}]}`))
		case "/isbn/9780140328721.json":
			_, _ = w.Write([]byte(`{
				"key": "/books/OL2M",
				"title": "Matilda",
				"number_of_pages": 240,
				"covers": [999]
			}`))
		case "/search.json":
			// Return empty docs to exercise ISBN fallback path.
			_, _ = w.Write([]byte(`{"docs": []}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithOpenLibraryBase(ts.URL), WithHTTPClient(ts.Client()))

	// Empty author object -> errNotFound.
	if _, err := svc.GetAuthorByOLKey(context.Background(), "OL_EMPTY"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for empty author, got %v", err)
	}

	// Empty work object -> errNotFound.
	if _, _, _, err := svc.GetBookByWorkKey(context.Background(), "OL_EMPTY"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for empty work, got %v", err)
	}

	// Work with author lookup failure + editions failure.
	book, author, editions, err := svc.GetBookByWorkKey(context.Background(), "OL_MISSING_AUTHOR")
	if err != nil {
		t.Fatalf("OL_MISSING_AUTHOR: %v", err)
	}
	if book.Overview != "Map description" || author.Title != "Unknown Author" || author.ForeignAuthorID != "/authors/OL_404" {
		t.Fatalf("unexpected book=%+v author=%+v", book, author)
	}
	if len(editions) != 0 {
		t.Fatalf("expected empty editions on error, got %+v", editions)
	}

	// Work with no authors array.
	_, author, editions, err = svc.GetBookByWorkKey(context.Background(), "OL_NO_AUTHOR")
	if err != nil {
		t.Fatalf("OL_NO_AUTHOR: %v", err)
	}
	if author.Title != "Unknown Author" || len(editions) != 1 || editions[0].Title != "Named Edition" {
		t.Fatalf("unexpected author=%+v editions=%+v", author, editions)
	}

	// ISBN fallback when search.json returns no docs.
	book, author, editions, err = svc.GetBookByISBN(context.Background(), "978-0140328721")
	if err != nil {
		t.Fatalf("GetBookByISBN fallback: %v", err)
	}
	if book.Title != "Matilda" || author.Title != "Unknown Author" || len(editions) != 1 || len(book.Images) != 1 {
		t.Fatalf("unexpected ISBN fallback: book=%+v author=%+v editions=%+v", book, author, editions)
	}
}

func TestOpenLibraryHelpers(t *testing.T) {
	s := &Service{}
	if s.openLibraryBase() != defaultOpenLibraryBase {
		t.Fatalf("default openLibraryBase = %q", s.openLibraryBase())
	}
	s2 := New(WithOpenLibraryBase("https://ol.example/"))
	if s2.openLibraryBase() != "https://ol.example" {
		t.Fatalf("override openLibraryBase = %q", s2.openLibraryBase())
	}

	if imgs := olCoverImages(nil); len(imgs) != 0 {
		t.Fatalf("nil covers = %+v", imgs)
	}
	if imgs := olCoverImages([]int{0}); len(imgs) != 0 {
		t.Fatalf("zero cover = %+v", imgs)
	}
	if imgs := olCoverImages([]int{42}); len(imgs) != 1 || !strings.Contains(imgs[0].RemoteURL, "42-L.jpg") {
		t.Fatalf("valid cover = %+v", imgs)
	}

	if got := normalizeOLKey("", "/works/"); got != "" {
		t.Fatalf("empty key = %q", got)
	}
	if got := normalizeOLKey("/works/OL1W", "/works/"); got != "/works/OL1W" {
		t.Fatalf("prefixed key = %q", got)
	}
	if got := normalizeOLKey("/books/OL1M", "/works/"); got != "/books/OL1M" {
		t.Fatalf("slash key = %q", got)
	}
	if got := normalizeOLKey("OL1W", "/works/"); got != "/works/OL1W" {
		t.Fatalf("bare key = %q", got)
	}

	isbnCases := []struct {
		in   string
		want string
	}{
		{"978-0-14-032872-1", "9780140328721"},
		{"isbn:030640615X", "030640615X"},
		{"isbn10:030640615x", "030640615x"},
		{"isbn13: 978 014 032 872 1", "9780140328721"},
		{"978014032872X", ""},
		{"12345", ""},
		{"030640615!", ""},
	}
	for _, tc := range isbnCases {
		if got := extractISBN(tc.in); got != tc.want {
			t.Errorf("extractISBN(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
