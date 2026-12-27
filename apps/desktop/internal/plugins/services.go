package plugins

import (
	"maps"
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
	// Tagline, About and Examples are the service's own words, from its plugin or
	// its MCP server's repository. They are shown as they are, in English.
	Tagline  string
	About    string
	Examples []string // What to ask an agent.
	// Repository is the GitHub repository whose "skills" folder is downloaded.
	Repository string
	// Skills are shown before the plugin is downloaded.
	Skills []Skill
	// Endpoint is the address of the MCP server. It stays the same, as the
	// sign-in belongs to it: limits are added when a request is forwarded.
	Endpoint string
	// Headers are sent with every request.
	Headers map[string]string
	// ReadOnlyQuery or ReadOnlyHeaders make the service refuse every change.
	ReadOnlyQuery   url.Values
	ReadOnlyHeaders map[string]string
	// ReadOnlyTools only read, although the service does not say so.
	ReadOnlyTools []string
	// Code signs in to a service that does not register its clients by itself.
	Code *CodeSignIn
	// AccountURL describes the user who signed in, or lists the organizations
	// they signed in to.
	AccountURL string
	// AccountTool tells who signed in, for a service whose sign-in is only good
	// for its MCP server.
	AccountTool string
	// RevokeURL withdraws a sign-in (RFC 7009). Without one the user does that in
	// the service's own settings. RevokeList tells that it takes a list of tokens
	// as JSON instead, from anyone who has them.
	RevokeURL  string
	RevokeList bool
	// Programs are the names of the service's local MCP servers.
	Programs []string
	// CodexApps are the IDs of the service's apps in ChatGPT. Codex loads an app
	// the user connected there, whether or not a Codex plugin brings it.
	CodexApps []string
}

// Skill is one of a service's Skills, with the description of its SKILL.md.
type Skill struct{ Name, Description string }

// CodeSignIn is a sign-in for which the user types a code on the service's page
// (RFC 8628). It needs no secret, which Hearth could not keep.
type CodeSignIn struct {
	ClientID string // Of the app that Hearth registered with the service.
	CodeURL  string
	TokenURL string
	// InstallURL is where the user chooses the repositories Hearth's app can
	// reach, and InstallationsURL counts the accounts they did that for.
	InstallURL       string
	InstallationsURL string
}

// ReadOnlyOption reports whether the service itself can refuse every change.
func (s Service) ReadOnlyOption() bool { return len(s.ReadOnlyQuery) > 0 || len(s.ReadOnlyHeaders) > 0 }

// Request returns the address and the headers of a request to the MCP server.
func (s Service) Request(readOnly bool) (string, map[string]string) {
	if !readOnly {
		return s.Endpoint, s.Headers
	}
	headers := maps.Clone(s.ReadOnlyHeaders)
	if headers == nil {
		headers = map[string]string{}
	}
	maps.Copy(headers, s.Headers)
	address, err := url.Parse(s.Endpoint)
	if err != nil || len(s.ReadOnlyQuery) == 0 {
		return s.Endpoint, headers
	}
	query := address.Query()
	maps.Copy(query, s.ReadOnlyQuery)
	address.RawQuery = query.Encode()
	return address.String(), headers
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
	Tagline:       "Access your Supabase projects and perform tasks like managing tables, fetching config, and querying data.",
	About:         "Official Supabase plugin in the vendor-neutral Open Plugin format with bundled Supabase skills and MCP access for project management, database work, auth, storage, and Postgres best practices.",
	Examples:      []string{"Set up Supabase Auth and protected routes for my app", "Review my Supabase schema and RLS policies for security issues", "Optimize my Postgres queries and indexes using Supabase best practices"},
	Repository:    "supabase-community/supabase-plugin",
	Skills:        supabaseSkills,
	Endpoint:      "https://mcp.supabase.com/mcp",
	ReadOnlyQuery: url.Values{"read_only": {"true"}},
	AccountURL:    "https://api.supabase.com/v1/organizations",
	Programs:      []string{"@supabase/mcp-server-supabase", "mcp-server-supabase"},
	CodexApps:     []string{"asdk_app_69d3e5ee6a708191baa733f7b8931995"},
}, {
	ID: "cloudflare", Name: "Cloudflare", Category: CategoryCloud, Developer: "Cloudflare", License: "Apache-2.0",
	Tagline:    "Build, test, and deploy applications on Cloudflare with platform guidance Skills and the Cloudflare MCP server.",
	About:      "Build, review, and operate on Cloudflare with guidance for Workers, Durable Objects, Agents SDK, Cloudflare One, Wrangler, web performance, Turnstile, and more, plus the Cloudflare Code Mode MCP server for live account, API, and documentation workflows.",
	Examples:   []string{"Deploy this project to Cloudflare Workers", "Which Cloudflare storage fits this app: D1, KV, R2 or Durable Objects?", "List my Cloudflare zones and Workers and flag anything that needs attention"},
	Repository: "cloudflare/skills",
	Skills:     cloudflareSkills,
	// What it may do depends on what the user grants while signing in, and the
	// service asks for more when a call needs it.
	Endpoint:      "https://mcp.cloudflare.com/mcp",
	ReadOnlyTools: []string{"docs", "search", "whoami"},
	AccountTool:   "whoami",
	RevokeURL:     "https://mcp.cloudflare.com/token",
}, {
	// GitHub publishes no Skills for it.
	ID: "github", Name: "GitHub", Category: CategoryCode, Developer: "GitHub",
	Tagline:  "Connect AI assistants to GitHub - manage repos, issues, PRs, and workflows through natural language.",
	About:    "The GitHub MCP Server connects AI tools directly to GitHub's platform. This gives AI agents, assistants, and chatbots the ability to read repositories and code files, manage issues and PRs, analyze code, and automate workflows. All through natural language interactions.",
	Examples: []string{"List my GitHub repositories", "List open pull requests in [owner/repo]", "Show me recent workflow runs in [owner/repo]"},
	Endpoint: "https://api.githubcopilot.com/mcp/",
	// The usual tools, and those for the runs and logs of Actions.
	Headers:         map[string]string{"X-MCP-Toolsets": "default,actions"},
	ReadOnlyHeaders: map[string]string{"X-MCP-Readonly": "true"},
	Code: &CodeSignIn{
		ClientID: githubClientID,
		CodeURL:  "https://github.com/login/device/code", TokenURL: "https://github.com/login/oauth/access_token",
		InstallURL: "https://github.com/apps/" + githubApp + "/installations/new", InstallationsURL: "https://api.github.com/user/installations?per_page=1",
	},
	AccountURL: "https://api.github.com/user",
	RevokeURL:  "https://api.github.com/credentials/revoke",
	RevokeList: true,
	Programs:   []string{"github-mcp-server", "@modelcontextprotocol/server-github"},
	CodexApps:  []string{"connector_76869538009648d5b282a4bb21c3d157"},
}}

// The GitHub App that Hearth signs in with: its public client ID, and its name
// in addresses.
const (
	githubClientID = "Iv23li3TnCmQKJD89tim"
	githubApp      = "hearth-desktop"
)

// Services returns the plugins Hearth offers.
func Services() []Service { return slices.Clone(services) }
