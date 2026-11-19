package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestWebsiteMetadataCannotFetchLocalTitleOrFollowPrivateIconRedirect(t *testing.T) {
	var privateCalls atomic.Int32
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		privateCalls.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<title>Private</title>"))
	}))
	defer private.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, private.URL, http.StatusFound)
	}))
	defer site.Close()
	service := NewWebsiteMetadata()
	for _, input := range []struct{ method, url string }{
		{"website.title", private.URL},
		{"website.favicon", site.URL},
	} {
		raw, _ := json.Marshal(map[string]string{"url": input.url})
		value, err := service.Handle(context.Background(), c.Request{Method: input.method, Params: raw})
		if err != nil || value.(websiteMetadataResult).Title != "" || len(value.(websiteMetadataResult).Icons) != 0 {
			t.Fatalf("%s exposed metadata: %v, %v", input.method, value, err)
		}
	}
	if privateCalls.Load() != 0 {
		t.Fatal("automatic metadata requests reached a different local origin")
	}
	for _, address := range []string{"::ffff:127.0.0.1", "169.254.169.254", "192.168.0.1", "100.64.0.1", "2001:db8::1"} {
		if publicWebsiteIP(netip.MustParseAddr(address)) {
			t.Fatalf("private or reserved address admitted: %s", address)
		}
	}
}

func TestWebsiteMetadataPrefersOpenGraphAndDiscoversDeclaredFavicon(t *testing.T) {
	var requests atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<head><title>Fallback</title><template><meta property="og:title" content="Inert"></template><meta property="og:title" content="A &amp; B"><link rel="icon" href="/icon.svg"></head>`))
		case "/icon.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6"/></svg>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	service := NewWebsiteMetadata()
	for _, suffix := range []string{"/one?x=1", "/two#fragment"} {
		raw, _ := json.Marshal(map[string]string{"url": site.URL + suffix})
		value, err := service.Handle(context.Background(), c.Request{Method: "website.favicon", Params: raw})
		if err != nil || len(value.(websiteMetadataResult).Icons) != 1 {
			t.Fatalf("declared favicon unavailable: %v, %v", value, err)
		}
	}
	if requests.Load() != 3 {
		t.Fatalf("page paths did not share the origin icon result: %d requests", requests.Load())
	}
	response, err := http.Get(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	title, _, _ := websiteHead(response)
	if title != "A & B" {
		t.Fatalf("expected active Open Graph title, got %q", title)
	}
	if title := cleanWebsiteTitle(strings.Repeat("x", 301)); title != "" {
		t.Fatal("oversized title replaced the URL")
	}
}
