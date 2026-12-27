package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// server answers the requests of the desktop app. It keeps nothing in memory or
// on disk between requests, so any number of them can share a database.
type server struct{ db *pgxpool.Pool }

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/plugin-catalog", s.readCatalog)
	return mux
}

// health tells a load balancer whether the server can do its work. The answer has
// a body: after an empty one, wrangler dev drops the next request to a container.
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Ping(r.Context()); err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, "ok\n")
}

// catalogCaching lets a cache in front of the server answer for five minutes by
// itself. After that it may use its copy for an hour while it asks again, and
// for a day while the server is down.
const catalogCaching = "public, max-age=300, stale-while-revalidate=3600, stale-if-error=86400"

// readCatalog sends the published catalog to anyone who asks. The app sends the
// revision it has as If-None-Match and usually gets an empty 304.
func (s *server) readCatalog(w http.ResponseWriter, r *http.Request) {
	signed, revision, err := publishedCatalog(r.Context(), s.db)
	if err != nil {
		fail(w, r, err)
		return
	}
	if revision == 0 {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "no plugin catalog is published", http.StatusNotFound)
		return
	}
	body, err := json.Marshal(signed)
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", catalogCaching)
	w.Header().Set("ETag", `"`+strconv.FormatInt(revision, 10)+`"`)
	// Compares the revisions, also in the weak form that a proxy which compresses
	// the answer makes of them.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// fail logs an error of the server itself and tells the client no details.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "the server cannot answer now", http.StatusServiceUnavailable)
}
