package runtime

import (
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
