package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestWebsiteMetadataCannotFetchLocalTitleOrFollowPrivateIconRedirect(t *testing.T) {
	t.Parallel()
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

type imageFixtureTransport func(*http.Request) (*http.Response, error)

func (f imageFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestMarkdownImageRuntimeReadsPublicRedirectAndRejectsLocalHop(t *testing.T) {
	t.Parallel()
	m := NewWebsiteMetadata()
	var privateRedirect bool
	var privateReached bool
	const content = "fixture image bytes"
	m.fetchImage = func(ctx context.Context, dest *url.URL) (*http.Response, error) {
		client := &http.Client{
			CheckRedirect: websiteRedirect(func(u *url.URL) bool {
				return websiteMetadataURL(u) && websiteMetadataHost(u.Hostname())
			}, true),
			Transport: imageFixtureTransport(func(request *http.Request) (*http.Response, error) {
				header := make(http.Header)
				switch request.URL.Host {
				case "images.example.test":
					target := "https://cdn.example.test/actual.png"
					if privateRedirect {
						target = "http://127.0.0.1/private.png"
					}
					header.Set("Location", target)
					return &http.Response{StatusCode: http.StatusFound, Header: header, Body: http.NoBody}, nil
				case "cdn.example.test":
					if request.Header.Get("Referer") != "" {
						t.Error("the image request exposed the first URL to another origin")
					}
					header.Set("Content-Type", "image/png")
					return &http.Response{StatusCode: http.StatusOK, Header: header, ContentLength: int64(len(content)), Body: io.NopCloser(strings.NewReader(content))}, nil
				default:
					privateReached = true
					return &http.Response{StatusCode: http.StatusForbidden, Header: header, Body: http.NoBody}, nil
				}
			}),
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, dest.String(), nil)
		if err != nil {
			return nil, err
		}
		return client.Do(request)
	}
	const source = "https://images.example.test/image.png?token=private"
	resource, err := m.openMarkdownImage(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := m.readMarkdownImage(t.Context(), resource.ResourceID)
	if err != nil || !chunk.EOF || string(chunk.Data) != content || resource.Size != int64(len(content)) {
		t.Fatalf("public redirect failed to deliver its image: %v", err)
	}
	m.mu.Lock()
	openBodies := len(m.imageBodies)
	m.mu.Unlock()
	if openBodies != 0 || len(m.images) != 0 {
		t.Fatal("completed image retained its HTTP body or active slot")
	}
	privateRedirect = true
	if _, err := m.openMarkdownImage(t.Context(), source); err == nil || privateReached {
		t.Fatal("a public Markdown image followed a redirect to a private address")
	}
}

func TestPublicMarkdownImagesStayOutsidePrivateHosts(t *testing.T) {
	t.Parallel()
	var privateCalls atomic.Int32
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		privateCalls.Add(1)
		w.Header().Set("Content-Type", "image/png")
	}))
	defer private.Close()
	m := NewWebsiteMetadata()
	for _, address := range []string{private.URL, "http://[::ffff:127.0.0.1]/image", "http://198.18.0.1/image", "https://user:pass@example.com/image"} {
		params, err := json.Marshal(c.MarkdownImageRequest{URL: address})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.HandleMarkdownImage(t.Context(), c.Request{Method: c.MarkdownImageOpenMethod, Params: params}); err == nil {
			t.Fatalf("automatic image admitted a non-public or credentialed destination: %s", address)
		}
	}
	if privateCalls.Load() != 0 {
		t.Fatal("automatic Markdown image requested a private URL")
	}
}

func TestMarkdownImageStreamingBoundsFramesAndClosesBody(t *testing.T) {
	t.Parallel()
	m := NewWebsiteMetadata()
	part := bytes.Repeat([]byte{'i'}, c.MarkdownImageChunkLimit)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.images <- struct{}{}
	m.imageBodies["image"] = &websiteImage{
		body:   io.NopCloser(io.MultiReader(bytes.NewReader(part), strings.NewReader("end"), strings.NewReader("excess"))),
		cancel: cancel, remaining: len(part) + 3,
	}
	chunk, err := m.readMarkdownImage(ctx, "image")
	if err != nil || chunk.EOF || !bytes.Equal(chunk.Data, part) {
		t.Fatalf("the first image chunk did not preserve the bounded payload: %v", err)
	}
	if _, err := m.readMarkdownImage(ctx, "image"); err == nil {
		t.Fatal("a streamed response exceeded the image byte budget")
	}
	if ctx.Err() == nil || len(m.images) != 0 || len(m.imageBodies) != 0 {
		t.Fatal("oversized image retained its body or active request slot")
	}
}

func TestWebsiteMetadataPrefersOpenGraphAndDiscoversDeclaredFavicon(t *testing.T) {
	t.Parallel()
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
