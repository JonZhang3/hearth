package plugins

import (
	"net/url"
	"slices"
	"strings"
)

// Groups of the plugin list, in the order it shows them.
const (
	CategoryCode  = "code"
	CategoryCloud = "cloud"
)

// Categories lists the groups.
var Categories = []string{CategoryCode, CategoryCloud}

// Service is a plugin for an online service: the official Skills in its
// repository, and the MCP server its tools come from.
type Service struct {
	ID        string
	Name      string
	Category  string
	Developer string
	License   string
	// Repository is the GitHub repository whose "skills" folder is downloaded.
	Repository string
	// Skills are shown before the plugin is downloaded.
	Skills []string
	// Endpoint is the address of the MCP server. It stays the same, as the
	// sign-in belongs to it: limits are added when a request is forwarded.
	Endpoint string
	// ReadOnlyQuery makes the service refuse every change.
	ReadOnlyQuery url.Values
	// ReadOnlyTools only read, although the service does not say so.
	ReadOnlyTools []string
	// AccountURL lists the organizations the user signed in to.
	AccountURL string
	// AccountTool tells who signed in, for a service whose sign-in is only good
	// for its MCP server.
	AccountTool string
	// RevokeURL withdraws a sign-in (RFC 7009). Without one the user does that in
	// the service's own settings.
	RevokeURL string
	// Programs are the names of the service's local MCP servers.
	Programs []string
	// CodexApps are the IDs of the service's apps in ChatGPT. Codex loads an app
	// the user connected there, whether or not a Codex plugin brings it.
	CodexApps []string
}

// Host is the service's address in a connection.
func (s Service) Host() string {
	address, _ := url.Parse(s.Endpoint)
	return address.Hostname()
}

// Origin is the scheme and host of the MCP server.
func (s Service) Origin() string {
	address, _ := url.Parse(s.Endpoint)
	return address.Scheme + "://" + address.Host
}

// Serves reports whether an MCP server at address, or started with command,
// reaches this service.
func (s Service) Serves(address string, command []string) bool {
	if parsed, err := url.Parse(address); err == nil && address != "" {
		return strings.EqualFold(parsed.Hostname(), s.Host())
	}
	return slices.ContainsFunc(command, func(word string) bool {
		// A local bridge to the service's own server names its address.
		return strings.Contains(word, "//"+s.Host()+"/") || slices.ContainsFunc(s.Programs, func(program string) bool {
			return strings.Contains(word, program)
		})
	})
}

var services = []Service{{
	ID: "supabase", Name: "Supabase", Category: CategoryCloud, Developer: "Supabase", License: "MIT",
	Repository:    "supabase-community/supabase-plugin",
	Skills:        []string{"supabase", "supabase-postgres-best-practices"},
	Endpoint:      "https://mcp.supabase.com/mcp",
	ReadOnlyQuery: url.Values{"read_only": {"true"}},
	AccountURL:    "https://api.supabase.com/v1/organizations",
	Programs:      []string{"@supabase/mcp-server-supabase", "mcp-server-supabase"},
	CodexApps:     []string{"asdk_app_69d3e5ee6a708191baa733f7b8931995"},
}, {
	ID: "cloudflare", Name: "Cloudflare", Category: CategoryCloud, Developer: "Cloudflare", License: "Apache-2.0",
	Repository: "cloudflare/skills",
	Skills: []string{"agents-sdk", "artifacts", "basin", "cf-cli", "cloudflare", "cloudflare-app-bootstrap", "cloudflare-email-service",
		"cloudflare-one", "cloudflare-one-migrations", "durable-objects", "flagship", "frameworks-on-cloudflare", "gateway-workers", "k2",
		"nextjs-on-cloudflare", "programmable-flow-protection", "sandbox-migrate-to-next", "sandbox-next", "sandbox-stable", "turnstile-spin",
		"web-perf", "workers-best-practices", "workers-development", "workers-profiling", "wrangler"},
	// What it may do depends on what the user grants while signing in, and the
	// service asks for more when a call needs it.
	Endpoint:      "https://mcp.cloudflare.com/mcp",
	ReadOnlyTools: []string{"docs", "search", "whoami"},
	AccountTool:   "whoami",
	RevokeURL:     "https://mcp.cloudflare.com/token",
}}

// Services returns the plugins Hearth offers.
func Services() []Service { return slices.Clone(services) }
