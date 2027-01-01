// Package plugincatalog defines the plugins that Hearth offers, which the server
// hands out and the desktop app reads. A plugin that needs no new code in the app
// is added by publishing data.
//
// It holds what a person has to decide or write down, and where to find the rest:
// the app reads the Skills, their descriptions and the license from the plugin's
// Source, and the tools and sign-in addresses from the service itself.
package plugincatalog

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Categories are the groups of the plugin list, in its order. The app brings
// their names, and shows a plugin of a group it does not know under "Other".
var Categories = []string{"code", "cloud", "productivity"}

// DefaultLanguage is that of the texts in a Plugin as they are edited, and what a
// client gets whose language a plugin has no translation for.
const DefaultLanguage = "en"

// translationLanguages are the other ones that the app offers.
var translationLanguages = []string{"ja", "zh-CN", "zh-HK", "zh-TW"}

// Language returns the language itself if plugins can be translated to it, and
// otherwise the default one.
func Language(language string) string {
	if slices.Contains(translationLanguages, language) {
		return language
	}
	return DefaultLanguage
}

// maxIconBytes bounds the SVG of a plugin.
const maxIconBytes = 16 << 10

// Catalog is the file in which plugins are edited.
type Catalog struct {
	Plugins []Draft `json:"plugins"`
}

// Draft is a plugin as it is edited: in the service's own words, and in the
// languages they were translated to.
type Draft struct {
	Plugin
	Translations map[string]Text `json:"translations,omitempty"`
}

// Text is what a translation replaces.
type Text struct {
	Tagline  string   `json:"tagline"`
	About    string   `json:"about"`
	Examples []string `json:"examples"`
}

// Versions returns the plugin once for each language it has.
func (d Draft) Versions() map[string]Plugin {
	versions := map[string]Plugin{DefaultLanguage: d.Plugin}
	for language, text := range d.Translations {
		plugin := d.Plugin
		plugin.Tagline, plugin.About, plugin.Examples = text.Tagline, text.About, text.Examples
		versions[language] = plugin
	}
	return versions
}

// Page is one part of the plugin list.
type Page struct {
	Plugins []Summary `json:"plugins"`
	// Next is what to ask for to get the next part. It is empty in the last one.
	Next string `json:"next,omitempty"`
}

// Summary is what the plugin list shows. It carries no signature, so nothing in
// it may decide where a sign-in goes: that is only in the Plugin.
type Summary struct {
	// ID never changes and is never used again for another plugin.
	ID string `json:"id"`
	// Revision grows each time the plugin is published. The app never replaces a
	// plugin with an older one.
	Revision  int64  `json:"revision,omitempty"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Developer string `json:"developer"`
	Tagline   string `json:"tagline"`
	Icon      Icon   `json:"icon"`
	// MinAppVersion is the oldest app that can use the plugin. Older ones leave
	// it out of the list.
	MinAppVersion string `json:"minAppVersion"`
}

// Plugin is an online service: the official Skills in its repository, and the
// MCP server its tools come from.
type Plugin struct {
	Summary
	// Withdrawn takes the plugin off the list. Its details stay available, so that
	// it goes on working for those who have added it.
	Withdrawn bool     `json:"withdrawn,omitempty"`
	About     string   `json:"about"`
	Examples  []string `json:"examples"`

	// Source is where the Skills come from. A service without Skills has none.
	Source *Source `json:"source,omitempty"`

	// Endpoint is the address of the MCP server. A sign-in belongs to it: after a
	// change the app asks the user to sign in again.
	Endpoint string `json:"endpoint"`
	// Headers are sent with every request.
	Headers map[string]string `json:"headers,omitempty"`
	// ReadOnlyQuery, ReadOnlyHeaders or ReadOnlyEndpoint make the service refuse
	// every change. The last one is used in place of Endpoint, with the same
	// sign-in, so it has to be on the same server.
	ReadOnlyQuery    map[string]string `json:"readOnlyQuery,omitempty"`
	ReadOnlyHeaders  map[string]string `json:"readOnlyHeaders,omitempty"`
	ReadOnlyEndpoint string            `json:"readOnlyEndpoint,omitempty"`
	// ReadOnlyTools only read, although the service does not say so.
	ReadOnlyTools []string `json:"readOnlyTools,omitempty"`

	// Code signs in to a service that does not register its clients by itself.
	Code *CodeSignIn `json:"code,omitempty"`
	// Resources lets the user see and change what an account can reach, for a
	// service where that is a choice of its own.
	Resources *Resources `json:"resources,omitempty"`
	// AccountURL describes the user who signed in, or lists the organizations
	// they signed in to. AccountTool does so for a service whose sign-in is only
	// good for its MCP server.
	AccountURL  string `json:"accountUrl,omitempty"`
	AccountTool string `json:"accountTool,omitempty"`
	// RevokeURL withdraws a sign-in (RFC 7009), for a service whose OAuth metadata
	// (RFC 8414) does not tell the address. RevokeList tells that it takes a list
	// of tokens as JSON instead.
	RevokeURL  string `json:"revokeUrl,omitempty"`
	RevokeList bool   `json:"revokeList,omitempty"`

	// Programs are the names of the service's local MCP servers, and CodexApps
	// the IDs of its apps in ChatGPT. Both find a connection the user already has.
	// A program that is an MCP server only with certain arguments is named with
	// them, such as "railway mcp".
	Programs  []string `json:"programs,omitempty"`
	CodexApps []string `json:"codexApps,omitempty"`
}

// Source is a public Git repository, on any host.
type Source struct {
	Repository string `json:"repository"` // The HTTPS address to clone.
	// Skills is the folder with one folder for each Skill.
	Skills string `json:"skills"`
	// Manifest is a JSON file whose "license" names the license.
	Manifest string `json:"manifest,omitempty"`
}

// Icon is the service's mark. A mark without a color is black or white,
// depending on the background.
type Icon struct {
	SVG   string `json:"svg"`
	Color string `json:"color,omitempty"` // As #rrggbb.
}

// CodeSignIn is a sign-in for which the user types a code on the service's page
// (RFC 8628). It needs no secret, which Hearth could not keep.
type CodeSignIn struct {
	ClientID string `json:"clientId"` // Of the app that Hearth registered with the service.
	// CodeURL and TokenURL are for a service whose OAuth metadata (RFC 8414) does
	// not tell them.
	CodeURL  string `json:"codeUrl,omitempty"`
	TokenURL string `json:"tokenUrl,omitempty"`
}

// GitHubRepositories are the repositories on which the user installed Hearth's
// GitHub App.
const GitHubRepositories = "github-repositories"

// Resources are what an account can reach, such as repositories. The app reads
// them from the service itself, with the user's sign-in.
type Resources struct {
	// Type names the code in the app that reads them. The app leaves out a type it
	// does not know, so a plugin that is useless without it needs a MinAppVersion.
	Type string `json:"type"`
	// ManageURL is the page of the service where the user changes the choice.
	ManageURL string `json:"manageUrl"`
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
	idPattern      = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	colorPattern   = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// ValidID reports whether id can be that of a plugin. The app names a folder
// after it.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Validate reports everything that is wrong with the catalog.
func (c Catalog) Validate() error {
	var errs []error
	seen := map[string]bool{}
	for _, plugin := range c.Plugins {
		if seen[plugin.ID] {
			errs = append(errs, fmt.Errorf("plugin %q: the ID is used twice", plugin.ID))
		}
		seen[plugin.ID] = true
		if err := plugin.validate(); err != nil {
			errs = append(errs, fmt.Errorf("plugin %q: %w", plugin.ID, err))
		}
		for language, text := range plugin.Translations {
			if !slices.Contains(translationLanguages, language) {
				errs = append(errs, fmt.Errorf("plugin %q: the app does not offer the language %q", plugin.ID, language))
			}
			if text.Tagline == "" || text.About == "" || len(text.Examples) == 0 {
				errs = append(errs, fmt.Errorf("plugin %q: the translation to %s is incomplete", plugin.ID, language))
			}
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
	check(ValidID(p.ID), "invalid ID")
	check(p.Name != "" && p.Developer != "", "name and developer are required")
	check(p.Tagline != "" && p.About != "" && len(p.Examples) > 0, "tagline, about and examples are required")
	check(slices.Contains(Categories, p.Category), "unknown category %q", p.Category)
	check(versionPattern.MatchString(p.MinAppVersion), "invalid minAppVersion %q", p.MinAppVersion)
	check(p.Icon.Color == "" || colorPattern.MatchString(p.Icon.Color), "invalid color %q", p.Icon.Color)
	check(len(p.Icon.SVG) <= maxIconBytes && isSVG(p.Icon.SVG), "the icon is not an SVG of at most %d bytes", maxIconBytes)
	if source := p.Source; source != nil {
		check(isHTTPS(source.Repository), "the repository is not an HTTPS address")
		// The app joins these with the folder it downloads to.
		check(fs.ValidPath(source.Skills), "invalid folder %q", source.Skills)
		check(source.Manifest == "" || fs.ValidPath(source.Manifest), "invalid manifest %q", source.Manifest)
	}

	// Tokens and codes go to these addresses.
	check(isHTTPS(p.Endpoint), "endpoint is not an HTTPS address")
	check(p.ReadOnlyEndpoint == "" || sameOrigin(p.ReadOnlyEndpoint, p.Endpoint), "readOnlyEndpoint is not on the server of endpoint")
	check(p.AccountURL == "" || isHTTPS(p.AccountURL), "accountUrl is not an HTTPS address")
	check(p.RevokeURL == "" || isHTTPS(p.RevokeURL), "revokeUrl is not an HTTPS address")
	check(!p.RevokeList || p.RevokeURL != "", "revokeList needs revokeUrl")
	check((p.AccountURL == "") != (p.AccountTool == ""), "exactly one of accountUrl and accountTool is required")
	if code := p.Code; code != nil {
		check(code.ClientID != "", "code has no clientId")
		check((code.CodeURL == "") == (code.TokenURL == ""), "codeUrl and tokenUrl belong together")
		check(code.CodeURL == "" || isHTTPS(code.CodeURL) && isHTTPS(code.TokenURL), "code has an address that is not HTTPS")
	}
	if resources := p.Resources; resources != nil {
		check(resources.Type == GitHubRepositories, "unknown resources %q", resources.Type)
		check(isHTTPS(resources.ManageURL), "manageUrl is not an HTTPS address")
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

// sameOrigin reports whether both addresses are on one server, reached by HTTPS.
func sameOrigin(a, b string) bool {
	first, errA := url.Parse(a)
	second, errB := url.Parse(b)
	return errA == nil && errB == nil && isHTTPS(a) && isHTTPS(b) && strings.EqualFold(first.Host, second.Host)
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
