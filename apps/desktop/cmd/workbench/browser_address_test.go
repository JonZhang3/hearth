package main

import "testing"

// Address bar input must open what the user named: text that is not a
// recognizable address is searched instead of sent to a made-up host.
func TestBrowserAddressBarSearchesTextThatIsNotAnAddress(t *testing.T) {
	for input, want := range map[string]string{
		"golang":             "https://www.google.com/search?q=golang",
		"main.go":            "https://www.google.com/search?q=main.go",
		"what is go":         "https://www.google.com/search?q=what%20is%20go",
		"3.14":               "https://www.google.com/search?q=3.14",
		"1/2":                "https://www.google.com/search?q=1%2F2",
		"example.com":        "https://example.com",
		"user.github.io":     "https://user.github.io",
		"foo.vercel.app":     "https://foo.vercel.app",
		"gov.uk/some-page":   "https://gov.uk/some-page",
		"github.io":          "https://github.io",
		"nas/admin":          "https://nas/admin",
		"router.lan":         "https://router.lan",
		"router.home.arpa":   "https://router.home.arpa",
		"localhost?x=1":      "http://localhost?x=1",
		"localhost:3000?x=1": "http://localhost:3000?x=1",
		"github.com/a/b?x=1": "https://github.com/a/b?x=1",
		"192.168.1.1:8080":   "https://192.168.1.1:8080",
		"localhost:3000":     "http://localhost:3000",
	} {
		if got := resolveBrowserAddress(input); got != want {
			t.Errorf("resolveBrowserAddress(%q) = %q, want %q", input, got, want)
		}
	}
}
