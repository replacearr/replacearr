package native

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func doJSON(t *testing.T, mux *http.ServeMux, method, path, token string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var b []byte
	if body != "" {
		b = []byte(body)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(method, path, token, b))
	return rr
}

func TestMoviesCRUD(t *testing.T) {
	_, _, mux := newTestStack(t)
	token := login(t, mux)

	// Create
	rr := doJSON(t, mux, http.MethodPost, "/api/v1/movies", token, `{"title":"Dune","year":2021,"tmdbId":438631,"monitored":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create movie: %d %s", rr.Code, rr.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.ID == 0 {
		t.Fatal("expected non-zero movie id")
	}

	// List
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/movies", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list movies: %d %s", rr.Code, rr.Body.String())
	}

	// Get
	rr = doJSON(t, mux, http.MethodGet, fmt.Sprintf("/api/v1/movies/%d", created.ID), token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("get movie: %d %s", rr.Code, rr.Body.String())
	}

	// Update
	rr = doJSON(t, mux, http.MethodPut, fmt.Sprintf("/api/v1/movies/%d", created.ID), token, `{"title":"Dune: Part One","year":2021,"tmdbId":438631,"monitored":false}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update movie: %d %s", rr.Code, rr.Body.String())
	}

	// Movie files & subtitles (empty)
	rr = doJSON(t, mux, http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/files", created.ID), token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("movie files: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, mux, http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/subtitles", created.ID), token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("movie subtitles: %d %s", rr.Code, rr.Body.String())
	}

	// Delete
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d", created.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete movie: %d %s", rr.Code, rr.Body.String())
	}

	// Not found / bad id
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/movies/999999", token, "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing movie, got %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/movies/abc", token, "")
	if rr.Code != http.StatusNotFound && rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400/404 for bad movie id, got %d", rr.Code)
	}
}

func TestProfilesRootFoldersTagsConfig(t *testing.T) {
	_, _, mux := newTestStack(t)
	token := login(t, mux)

	// Qualities
	rr := doJSON(t, mux, http.MethodGet, "/api/v1/qualities", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("qualities: %d", rr.Code)
	}

	// Profiles CRUD
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/profiles", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list profiles: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/profiles", token, `{"name":"Custom 4K","mediaType":"movie","upgradeAllowed":true,"cutoff":19}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create profile: %d %s", rr.Code, rr.Body.String())
	}
	var prof struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &prof)
	rr = doJSON(t, mux, http.MethodPut, fmt.Sprintf("/api/v1/profiles/%d", prof.ID), token, `{"name":"Custom 4K v2","mediaType":"movie","upgradeAllowed":true,"cutoff":19}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update profile: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/profiles/%d", prof.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete profile: %d", rr.Code)
	}

	// Root folders CRUD
	rfPath := t.TempDir()
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/rootfolders", token, fmt.Sprintf(`{"path":%q,"mediaType":"tv"}`, rfPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create rootfolder: %d %s", rr.Code, rr.Body.String())
	}
	var rf struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &rf)
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/rootfolders", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list rootfolders: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/rootfolders/%d", rf.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete rootfolder: %d", rr.Code)
	}

	// Tags CRUD
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/tags", token, `{"label":"anime"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create tag: %d %s", rr.Code, rr.Body.String())
	}
	var tag struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &tag)
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/tags", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list tags: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodGet, fmt.Sprintf("/api/v1/tags/%d", tag.ID), token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("get tag: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/tags/%d", tag.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete tag: %d", rr.Code)
	}

	// Config GET/PUT & rotate API key
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/config", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("get config: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodPut, "/api/v1/config", token, rr.Body.String())
	if rr.Code != http.StatusOK {
		t.Fatalf("put config: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/config/apikey", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("rotate apikey: %d %s", rr.Code, rr.Body.String())
	}
}

func TestIndexersDownloadClientsAndProxiesCRUD(t *testing.T) {
	_, _, mux := newTestStack(t)
	token := login(t, mux)

	// Indexers CRUD
	rr := doJSON(t, mux, http.MethodPost, "/api/v1/indexers", token, `{"name":"TestTorznab","protocol":"torrent","implementation":"Torznab","baseUrl":"http://127.0.0.1:9117","enable":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create indexer: %d %s", rr.Code, rr.Body.String())
	}
	var idx struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &idx)
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/indexers", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list indexers: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodPut, fmt.Sprintf("/api/v1/indexers/%d", idx.ID), token, `{"name":"TestTorznab2","protocol":"torrent","implementation":"Torznab","baseUrl":"http://127.0.0.1:9117","enable":false}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update indexer: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/indexers/%d", idx.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete indexer: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/indexers/definitions", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list definitions: %d", rr.Code)
	}

	// Download clients CRUD
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/downloadclients", token, `{"name":"qBit","implementation":"qBittorrent","baseUrl":"http://localhost:8080","enable":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create dc: %d %s", rr.Code, rr.Body.String())
	}
	var dc struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &dc)
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/downloadclients", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list dc: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodPut, fmt.Sprintf("/api/v1/downloadclients/%d", dc.ID), token, `{"name":"qBit2","implementation":"qBittorrent","baseUrl":"http://localhost:8081","enable":false}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update dc: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/downloadclients/%d", dc.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete dc: %d", rr.Code)
	}

	// Indexer proxies CRUD + clearances
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/indexerproxies", token, `{"name":"Flare","implementation":"FlareSolverr","host":"http://flaresolverr:8191","enable":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create proxy: %d %s", rr.Code, rr.Body.String())
	}
	var prx struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &prx)
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/indexerproxies", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list proxies: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodPut, fmt.Sprintf("/api/v1/indexerproxies/%d", prx.ID), token, `{"name":"Flare2","implementation":"FlareSolverr","host":"http://flaresolverr:8191","enable":false}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update proxy: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/indexerproxies/%d", prx.ID), token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete proxy: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodGet, "/api/v1/flaresolverr/clearances", token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list clearances: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodDelete, "/api/v1/flaresolverr/clearances", token, "")
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("clear clearances: %d", rr.Code)
	}
}

func TestMusicBooksBlocklistAndSystemEndpoints(t *testing.T) {
	_, _, mux := newTestStack(t)
	token := login(t, mux)

	// Artists CRUD
	rr := doJSON(t, mux, http.MethodPost, "/api/v1/artists", token, `{"title":"Daft Punk","musicBrainzId":"056e4f3e-d505-4dad-8ec1-d04f521cbb56","monitored":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create artist: %d %s", rr.Code, rr.Body.String())
	}
	var artist struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &artist)
	if rr = doJSON(t, mux, http.MethodGet, "/api/v1/artists", token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list artists: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodGet, fmt.Sprintf("/api/v1/albums?artistId=%d", artist.ID), token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list albums: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodGet, "/api/v1/tracks?albumId=1", token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list tracks: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/artists/%d", artist.ID), token, ""); rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete artist: %d", rr.Code)
	}

	// Authors & Books CRUD
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/authors", token, `{"name":"Frank Herbert","title":"Frank Herbert","openLibraryId":"OL79034A","monitored":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create author: %d %s", rr.Code, rr.Body.String())
	}
	var author struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &author)
	if rr = doJSON(t, mux, http.MethodGet, "/api/v1/authors", token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list authors: %d", rr.Code)
	}
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/books", token, fmt.Sprintf(`{"authorId":%d,"title":"Dune","mediaType":"ebook","monitored":true}`, author.ID))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create book: %d %s", rr.Code, rr.Body.String())
	}
	var bookResp struct {
		Book struct{ ID int64 `json:"id"` } `json:"book"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &bookResp)
	book := bookResp.Book
	if rr = doJSON(t, mux, http.MethodGet, "/api/v1/books", token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list books: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodGet, fmt.Sprintf("/api/v1/editions?bookId=%d", book.ID), token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list editions: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/books/%d", book.ID), token, ""); rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete book: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/authors/%d", author.ID), token, ""); rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete author: %d", rr.Code)
	}

	// Blocklist CRUD
	rr = doJSON(t, mux, http.MethodPost, "/api/v1/blocklist", token, `{"mediaType":"movie","sourceTitle":"Bad.Release.2024","protocol":"torrent"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create blocklist: %d %s", rr.Code, rr.Body.String())
	}
	var bl struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &bl)
	if rr = doJSON(t, mux, http.MethodGet, "/api/v1/blocklist", token, ""); rr.Code != http.StatusOK {
		t.Fatalf("list blocklist: %d", rr.Code)
	}
	if rr = doJSON(t, mux, http.MethodDelete, fmt.Sprintf("/api/v1/blocklist/%d", bl.ID), token, ""); rr.Code != http.StatusNoContent && rr.Code != http.StatusOK {
		t.Fatalf("delete blocklist: %d", rr.Code)
	}

	// System / Queue / Calendar / History / Plugins / SubtitleProfiles
	for _, ep := range []string{
		"/api/v1/queue",
		"/api/v1/calendar",
		"/api/v1/history",
		"/api/v1/system/healthchecks",
		"/api/v1/system/tasks",
		"/api/v1/system/backup",
		"/api/v1/plugins",
		"/api/v1/subtitleprofiles",
		"/api/v1/episodes",
	} {
		rr = doJSON(t, mux, http.MethodGet, ep, token, "")
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s: status %d body=%s", ep, rr.Code, rr.Body.String())
		}
	}
}
