// Package plugincatalog defines the list of plugins that Hearth offers, which
// the server hands out and the desktop app reads. A plugin that needs no new
// code in the app is added by publishing data.
package plugincatalog

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// DefaultLanguage is the language every text has. The app falls back to it for
// a language that is missing.
const DefaultLanguage = "en"

// Languages are those the app offers.
var Languages = []string{DefaultLanguage, "ja", "zh-CN", "zh-HK", "zh-TW"}

// maxIconBytes bounds the SVG of a plugin.
const maxIconBytes = 16 << 10

// Catalog is everything the app needs to list, describe and connect plugins.
type Catalog struct {
	// Revision grows with every published catalog. The app never replaces its
	// catalog with an older one.
	Revision int64 `json:"revision,omitempty"`
	// Categories are the groups of the plugin list, by position.
	Categories []Category `json:"categories"`
	Plugins    []Plugin   `json:"plugins"`
}

// Category is a group of the plugin list.
type Category struct {
	ID       string            `json:"id"`
	Position int               `json:"position"` // Lower ones come first.
	Names    map[string]string `json:"names"`    // By language.
}

// Plugin is an online service: the official Skills in its repository, and the
// MCP server its tools come from.
type Plugin struct {
	// ID never changes and is never used again for another plugin.
	ID        string `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Developer string `json:"developer"`
	License   string `json:"license,omitempty"`
	// MinAppVersion is the oldest app that can use the plugin. Older ones leave
	// it out of the list.
	MinAppVersion string `json:"minAppVersion"`
	// Withdrawn hides the plugin from users who have not added it. It stays in
	// the catalog, so that it goes on working for those who have.
	Withdrawn bool            `json:"withdrawn,omitempty"`
	Icon      Icon            `json:"icon"`
	Texts     map[string]Text `json:"texts"` // By language.

	// Repository is the GitHub repository whose "skills" folder is downloaded.
	// It is empty for a service without Skills.
	Repository string `json:"repository,omitempty"`
	// Skills are shown before the plugin is downloaded.
	Skills []string `json:"skills,omitempty"`

	// Endpoint is the address of the MCP server. A sign-in belongs to it: after a
	// change the app asks the user to sign in again.
	Endpoint string `json:"endpoint"`
	// Headers are sent with every request.
	Headers map[string]string `json:"headers,omitempty"`
	// ReadOnlyQuery or ReadOnlyHeaders make the service refuse every change.
	ReadOnlyQuery   map[string]string `json:"readOnlyQuery,omitempty"`
	ReadOnlyHeaders map[string]string `json:"readOnlyHeaders,omitempty"`
	// ReadOnlyTools only read, although the service does not say so.
	ReadOnlyTools []string `json:"readOnlyTools,omitempty"`

	// Code signs in to a service that does not register its clients by itself.
	Code *CodeSignIn `json:"code,omitempty"`
	// AccountURL describes the user who signed in, or lists the organizations
	// they signed in to. AccountTool does so for a service whose sign-in is only
	// good for its MCP server.
	AccountURL  string `json:"accountUrl,omitempty"`
	AccountTool string `json:"accountTool,omitempty"`
	// RevokeURL withdraws a sign-in (RFC 7009). RevokeList tells that it takes a
	// list of tokens as JSON instead.
	RevokeURL  string `json:"revokeUrl,omitempty"`
	RevokeList bool   `json:"revokeList,omitempty"`

	// Programs are the names of the service's local MCP servers, and CodexApps
	// the IDs of its apps in ChatGPT. Both find a connection the user already has.
	Programs  []string `json:"programs,omitempty"`
	CodexApps []string `json:"codexApps,omitempty"`
}

// Icon is the service's mark. A mark without a color is black or white,
// depending on the background.
type Icon struct {
	SVG   string `json:"svg"`
	Color string `json:"color,omitempty"` // As #rrggbb.
}

// Text is what Hearth says about a plugin in one language.
type Text struct {
	Tagline  string   `json:"tagline"`
	About    string   `json:"about"`
	Examples []string `json:"examples"`
	// Skills has one line by Skill name.
	Skills map[string]string `json:"skills,omitempty"`
}

// CodeSignIn is a sign-in for which the user types a code on the service's page
// (RFC 8628). It needs no secret, which Hearth could not keep.
type CodeSignIn struct {
	ClientID string `json:"clientId"` // Of the app that Hearth registered with the service.
	CodeURL  string `json:"codeUrl"`
	TokenURL string `json:"tokenUrl"`
	// InstallURL is where the user chooses the repositories Hearth's app can
	// reach, and InstallationsURL counts the accounts they did that for.
	InstallURL       string `json:"installUrl,omitempty"`
	InstallationsURL string `json:"installationsUrl,omitempty"`
}

// Decode reads a catalog that a person wrote. A misspelled field is an error, as
// it would silently drop a limit such as readOnlyHeaders.
func Decode(from io.Reader) (Catalog, error) {
	var catalog Catalog
	decoder := json.NewDecoder(from)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&catalog)
	return catalog, err
}

var (
	idPattern         = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	versionPattern    = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	colorPattern      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// Validate reports everything that is wrong with the catalog.
func (c Catalog) Validate() error {
	var errs []error
	var categories, plugins []string
	for _, category := range c.Categories {
		if !idPattern.MatchString(category.ID) || slices.Contains(categories, category.ID) {
			errs = append(errs, fmt.Errorf("category %q: the ID is invalid or used twice", category.ID))
		}
		categories = append(categories, category.ID)
		for _, language := range Languages {
			if category.Names[language] == "" {
				errs = append(errs, fmt.Errorf("category %q: no name in %s", category.ID, language))
			}
		}
	}
	for _, plugin := range c.Plugins {
		if slices.Contains(plugins, plugin.ID) {
			errs = append(errs, fmt.Errorf("plugin %q: the ID is used twice", plugin.ID))
		}
		plugins = append(plugins, plugin.ID)
		if !slices.Contains(categories, plugin.Category) {
			errs = append(errs, fmt.Errorf("plugin %q: unknown category %q", plugin.ID, plugin.Category))
		}
		if err := plugin.validate(); err != nil {
			errs = append(errs, fmt.Errorf("plugin %q: %w", plugin.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (p Plugin) validate() error {
	var errs []error
	check := func(ok bool, format string, args ...any) {
		if !ok {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}
	check(idPattern.MatchString(p.ID), "invalid ID")
	check(p.Name != "" && p.Developer != "", "name and developer are required")
	check(versionPattern.MatchString(p.MinAppVersion), "invalid minAppVersion %q", p.MinAppVersion)
	check(p.Icon.Color == "" || colorPattern.MatchString(p.Icon.Color), "invalid color %q", p.Icon.Color)
	check(len(p.Icon.SVG) <= maxIconBytes && isSVG(p.Icon.SVG), "the icon is not an SVG of at most %d bytes", maxIconBytes)
	check(p.Repository == "" || repositoryPattern.MatchString(p.Repository), "invalid repository %q", p.Repository)
	check((p.Repository == "") == (len(p.Skills) == 0), "repository and skills belong together")
	for _, language := range Languages {
		text, ok := p.Texts[language]
		check(ok && text.Tagline != "" && text.About != "" && len(text.Examples) > 0, "texts in %s are incomplete", language)
		for _, skill := range p.Skills {
			check(text.Skills[skill] != "", "the Skill %q has no text in %s", skill, language)
		}
	}

	// Tokens and codes go to these addresses.
	check(isHTTPS(p.Endpoint), "endpoint is not an HTTPS address")
	check(p.AccountURL == "" || isHTTPS(p.AccountURL), "accountUrl is not an HTTPS address")
	check(p.RevokeURL == "" || isHTTPS(p.RevokeURL), "revokeUrl is not an HTTPS address")
	check((p.AccountURL == "") != (p.AccountTool == ""), "exactly one of accountUrl and accountTool is required")
	if code := p.Code; code != nil {
		check(code.ClientID != "", "code has no clientId")
		check(isHTTPS(code.CodeURL) && isHTTPS(code.TokenURL), "code has an address that is not HTTPS")
		check((code.InstallURL == "") == (code.InstallationsURL == ""), "installUrl and installationsUrl belong together")
		check(code.InstallURL == "" || isHTTPS(code.InstallURL) && isHTTPS(code.InstallationsURL), "code has an address that is not HTTPS")
	}
	for _, headers := range []map[string]string{p.Headers, p.ReadOnlyHeaders} {
		for name := range headers {
			// The app adds the user's own sign-in there.
			check(http.CanonicalHeaderKey(name) != "Authorization", "headers cannot hold a sign-in")
		}
	}
	return errors.Join(errs...)
}

func isHTTPS(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

// isSVG reports whether text is one well-formed svg element.
func isSVG(text string) bool {
	decoder := xml.NewDecoder(strings.NewReader(text))
	root := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return root
		}
		if err != nil {
			return false
		}
		if start, ok := token.(xml.StartElement); ok && !root {
			if start.Name.Local != "svg" {
				return false
			}
			root = true
		}
	}
}
