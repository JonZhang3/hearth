package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/internal/plugincatalog"
	"github.com/jackc/pgx/v5/pgxpool"
)

// server answers the requests of the desktop app. It keeps nothing in memory or
// on disk between requests, so any number of them can share a database.
type server struct{ db *pgxpool.Pool }

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/plugins", s.listPlugins)
	mux.HandleFunc("GET /v1/plugins/{id}", s.readPlugin)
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

// pluginCaching lets a cache in front of the server answer for five minutes by
// itself. After that it may use its copy for an hour while it asks again, and
// for a day while the server is down.
const pluginCaching = "public, max-age=300, stale-while-revalidate=3600, stale-if-error=86400"

// How many plugins a page has, unless the app asks for another number, and the
// most it can ask for.
const defaultPageSize, maxPageSize = 50, 100

// listPlugins sends one page of the plugin list to anyone who asks, in the
// language they ask for.
func (s *server) listPlugins(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit := defaultPageSize
	if text := query.Get("limit"); text != "" {
		var err error
		if limit, err = strconv.Atoi(text); err != nil || limit < 1 || limit > maxPageSize {
			http.Error(w, fmt.Sprintf("limit is a number from 1 to %d", maxPageSize), http.StatusBadRequest)
			return
		}
	}
	after := query.Get("after")
	if after != "" && !plugincatalog.ValidID(after) {
		http.Error(w, "after is the ID of a plugin", http.StatusBadRequest)
		return
	}
	page, err := listPlugins(r.Context(), s.db, plugincatalog.Language(query.Get("language")), after, limit)
	if err != nil {
		fail(w, r, err)
		return
	}
	body, err := json.Marshal(page)
	if err != nil {
		fail(w, r, err)
		return
	}
	sendJSON(w, r, fmt.Sprintf("%x", sha256.Sum256(body)), body)
}

// readPlugin sends the details of one plugin with their signature, in the
// language that is asked for. A withdrawn plugin still has its details, for those
// who use it.
func (s *server) readPlugin(w http.ResponseWriter, r *http.Request) {
	var plugin publishedPlugin
	if id := r.PathValue("id"); plugincatalog.ValidID(id) {
		var err error
		if plugin, err = readPlugin(r.Context(), s.db, id, plugincatalog.Language(r.URL.Query().Get("language"))); err != nil {
			fail(w, r, err)
			return
		}
	}
	if plugin.revision == 0 {
		w.Header().Set("Cache-Control", "no-store") // It may be published any moment.
		http.Error(w, "there is no such plugin", http.StatusNotFound)
		return
	}
	w.Header().Set(plugincatalog.SignatureHeader, base64.StdEncoding.EncodeToString(plugin.signature))
	w.Header().Set("Content-Language", plugin.language)
	sendJSON(w, r, fmt.Sprintf("%d-%s", plugin.revision, plugin.language), plugin.definition)
}

// sendJSON sends body with a tag that changes whenever it does. The app sends the
// tag it has as If-None-Match and usually gets an empty 304, also for the weak
// form that a proxy which compresses the answer makes of it.
func sendJSON(w http.ResponseWriter, r *http.Request, tag string, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", pluginCaching)
	w.Header().Set("ETag", `"`+tag+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// fail logs an error of the server itself and tells the client no details.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "the server cannot answer now", http.StatusServiceUnavailable)
}
