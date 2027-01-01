package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const websiteMetadataLimit = 256 << 10

type WebsiteMetadata struct {
	mu          sync.Mutex
	entries     map[string]*websiteMetadataEntry
	titles      chan struct{}
	icons       chan struct{}
	images      chan struct{}
	imageBodies map[string]*websiteImage
	fetchImage  func(context.Context, *url.URL) (*http.Response, error)
}

type websiteMetadataEntry struct {
	done    chan struct{}
	expires time.Time
	value   websiteMetadataResult
}

type websiteMetadataResult struct {
	Title string                `json:"title,omitempty"`
	Icons []websiteMetadataIcon `json:"icons,omitempty"`
}

type websiteMetadataIcon struct {
	MIME string `json:"mime"`
	Data []byte `json:"data"`
}

func NewWebsiteMetadata() *WebsiteMetadata {
	return &WebsiteMetadata{
		entries:     make(map[string]*websiteMetadataEntry),
		titles:      make(chan struct{}, 4),
		icons:       make(chan struct{}, 8),
		images:      make(chan struct{}, 3),
		imageBodies: make(map[string]*websiteImage),
		fetchImage: func(ctx context.Context, dest *url.URL) (*http.Response, error) {
			return websiteFetchChecked(ctx, dest, "", "image/*", true)
		},
	}
}

// Handle coalesces metadata lookups without sharing cookies or browser storage.
func (m *WebsiteMetadata) Handle(ctx context.Context, request c.Request) (any, error) {
	var input struct {
		URL      string `json:"url"`
		Discover bool   `json:"discover"`
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	page, err := url.Parse(input.URL)
	if err != nil || !websiteMetadataURL(page) {
		return nil, errors.New("Invalid website metadata URL")
	}
	page.Fragment, page.RawFragment = "", ""
	isIcon := request.Method == "website.favicon"
	if isIcon {
		page.Path, page.RawPath, page.RawQuery, page.ForceQuery = "/", "", "", false
	} else if !websiteMetadataHost(page.Hostname()) {
		return websiteMetadataResult{}, nil
	}
	key := request.Method + " " + page.String()
	if isIcon && input.Discover {
		key += " discover"
	}
	m.mu.Lock()
	entry := m.entries[key]
	if entry == nil || !entry.expires.IsZero() && time.Now().After(entry.expires) {
		if len(m.entries) >= 256 && entry == nil {
			var oldest string
			var until time.Time
			for candidate, cached := range m.entries {
				if !cached.expires.IsZero() && (until.IsZero() || cached.expires.Before(until)) {
					oldest, until = candidate, cached.expires
				}
			}
			if oldest == "" {
				m.mu.Unlock()
				return websiteMetadataResult{}, nil
			}
			delete(m.entries, oldest)
		}
		entry = &websiteMetadataEntry{done: make(chan struct{})}
		m.entries[key] = entry
		go m.load(entry, page, isIcon, input.Discover)
	}
	m.mu.Unlock()
	select {
	case <-entry.done:
		return entry.value, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *WebsiteMetadata) load(entry *websiteMetadataEntry, page *url.URL, isIcon, discover bool) {
	queue := m.titles
	if isIcon {
		queue = m.icons
	}
	queue <- struct{}{}
	defer func() { <-queue }()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var value websiteMetadataResult
	if isIcon {
		value.Icons = websiteIcons(ctx, page, discover)
	} else if response, err := websiteFetch(ctx, page, "", "text/html"); err == nil {
		value.Title, _, _ = websiteHead(response)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry.value = value
	ttl := 5 * time.Minute
	if value.Title != "" || len(value.Icons) > 0 {
		ttl = time.Hour
	}
	entry.expires = time.Now().Add(ttl)
	close(entry.done)
}

func websiteMetadataURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && len(u.String()) <= 4096
}

func websiteMetadataHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || publicWebsiteIP(ip)
}

var websiteBlockedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2001::/32"),
}
var websiteFakeIP = netip.MustParsePrefix("198.18.0.0/15")
var websiteIPv6 = netip.MustParsePrefix("2000::/3")

func publicWebsiteIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !websiteIPv6.Contains(ip) {
		return false
	}
	for _, blocked := range websiteBlockedNetworks {
		if blocked.Contains(ip) {
			return false
		}
	}
	return true
}

func websiteOrigin(u *url.URL) string { return u.Scheme + "://" + u.Host }

// websiteFetch pins the checked DNS address to the socket on each redirect.
// Loopback favicon discovery is allowed only for an explicit loopback origin.
func websiteFetch(ctx context.Context, target *url.URL, loopbackOrigin, accept string) (*http.Response, error) {
	return websiteFetchChecked(ctx, target, loopbackOrigin, accept, false)
}

func websiteFetchChecked(ctx context.Context, target *url.URL, loopbackOrigin, accept string, publicOnly bool) (*http.Response, error) {
	validate := func(u *url.URL) bool {
		return websiteMetadataURL(u) && (!publicOnly && websiteOrigin(u) == loopbackOrigin || websiteMetadataHost(u.Hostname()))
	}
	if !validate(target) {
		return nil, errors.New("Website metadata target is unavailable")
	}
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 64 << 10}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(addresses) == 0 {
			return nil, errors.New("Cannot resolve website metadata host")
		}
		explicitLoopback := loopbackOrigin == "http://"+address || loopbackOrigin == "https://"+address ||
			loopbackOrigin == "http://"+host || loopbackOrigin == "https://"+host
		hostIsDomain := net.ParseIP(host) == nil && strings.Contains(host, ".")
		for _, ip := range addresses {
			fakeIP := hostIsDomain && websiteFakeIP.Contains(ip.Unmap())
			if !publicWebsiteIP(ip) && (publicOnly || !fakeIP && (!explicitLoopback || !ip.IsLoopback())) {
				return nil, errors.New("Non-public website metadata address")
			}
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(addresses[0].String(), port))
	}
	client := &http.Client{Transport: transport, CheckRedirect: websiteRedirect(validate, publicOnly)}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("Accept-Encoding", "identity")
	return client.Do(request)
}

func websiteRedirect(validate func(*url.URL) bool, publicOnly bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !validate(req.URL) {
			return errors.New("Invalid website metadata redirect")
		}
		if publicOnly {
			req.Header.Del("Referer")
		}
		return nil
	}
}

var genericWebsiteTitle = regexp.MustCompile(`(?i)^(sign in|log in|login|登录|登入|access denied|forbidden|not found|404( not found)?|just a moment\.*|attention required!?|checking your browser)(\s*[|–—-].*)?$`)

func cleanWebsiteTitle(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if len(utf16.Encode([]rune(value))) > 300 || genericWebsiteTitle.MatchString(value) {
		return ""
	}
	return value
}

// websiteHead stops at the end of the real head and skips inert template content.
func websiteHead(response *http.Response) (title, base string, icons []string) {
	defer func() { _ = response.Body.Close() }()
	contentType := response.Header.Get("Content-Type")
	if response.StatusCode < 200 || response.StatusCode >= 300 || !strings.Contains(strings.ToLower(contentType), "text/html") {
		return
	}
	if encoding := response.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		return
	}
	reader, err := charset.NewReader(io.LimitReader(response.Body, websiteMetadataLimit), contentType)
	if err != nil {
		return
	}
	tokenizer := html.NewTokenizer(reader)
	var ogTitle string
	var templateDepth int
	for {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			break
		}
		token := tokenizer.Token()
		if token.Data == "template" {
			switch kind {
			case html.StartTagToken:
				templateDepth++
			case html.EndTagToken:
				templateDepth = max(0, templateDepth-1)
			}
		}
		if templateDepth != 0 {
			continue
		}
		if kind == html.EndTagToken && token.Data == "head" || kind == html.StartTagToken && token.Data == "body" {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		attr := func(key string) string {
			for _, attribute := range token.Attr {
				if attribute.Key == key {
					return attribute.Val
				}
			}
			return ""
		}
		switch token.Data {
		case "title":
			if tokenizer.Next() == html.TextToken {
				title = cleanWebsiteTitle(tokenizer.Token().Data)
			}
		case "meta":
			if ogTitle == "" && strings.EqualFold(attr("property"), "og:title") {
				ogTitle = cleanWebsiteTitle(attr("content"))
			}
		case "base":
			if base == "" {
				base = attr("href")
			}
		case "link":
			for _, rel := range strings.Fields(strings.ToLower(attr("rel"))) {
				if (rel == "icon" || rel == "apple-touch-icon") && len(icons) < 4 && attr("href") != "" {
					icons = append(icons, attr("href"))
					break
				}
			}
		}
	}
	if ogTitle != "" {
		title = ogTitle
	}
	return
}

func websiteIcons(ctx context.Context, origin *url.URL, discover bool) []websiteMetadataIcon {
	loopback := ""
	ip, _ := netip.ParseAddr(origin.Hostname())
	if origin.Hostname() == "localhost" || ip.IsLoopback() {
		loopback = websiteOrigin(origin)
	}
	load := func(target *url.URL) (websiteMetadataIcon, bool) {
		response, err := websiteFetch(ctx, target, loopback, "image/*,text/html;q=0.5")
		if err != nil {
			return websiteMetadataIcon{}, false
		}
		defer func() { _ = response.Body.Close() }()
		kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		switch kind {
		case "image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml", "image/x-icon", "image/vnd.microsoft.icon", "image/avif":
		default:
			return websiteMetadataIcon{}, false
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 || response.ContentLength > websiteMetadataLimit {
			return websiteMetadataIcon{}, false
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, websiteMetadataLimit+1))
		return websiteMetadataIcon{MIME: kind, Data: data}, err == nil && len(data) > 0 && len(data) <= websiteMetadataLimit
	}
	var results []websiteMetadataIcon
	conventional := origin.ResolveReference(&url.URL{Path: "/favicon.ico"})
	if !discover {
		if icon, ok := load(conventional); ok {
			return []websiteMetadataIcon{icon}
		}
	}
	response, err := websiteFetch(ctx, origin, loopback, "text/html")
	if err != nil {
		return results
	}
	_, base, icons := websiteHead(response)
	home := response.Request.URL
	if base, err := home.Parse(base); err == nil && websiteMetadataURL(base) {
		home = base
	}
	seen := map[string]bool{conventional.String(): true}
	for _, href := range icons {
		target, err := home.Parse(href)
		if err != nil || seen[target.String()] {
			continue
		}
		seen[target.String()] = true
		if icon, ok := load(target); ok {
			results = append(results, icon)
		}
	}
	return results
}
