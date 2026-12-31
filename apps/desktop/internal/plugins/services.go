package plugins

import (
	"bytes"
	"cmp"
	_ "embed"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/JonZhang3/hearth/internal/plugincatalog"
)

// Service is a plugin for an online service, as the server describes it.
type Service struct{ plugincatalog.Plugin }

// catalogJSON has the plugins that the app offers until it has read the server's
// list for the first time. Import the same file to fill a new server.
//
//go:embed catalog.json
var catalogJSON []byte

var builtin = sync.OnceValue(func() []plugincatalog.Draft {
	catalog, err := plugincatalog.Decode(bytes.NewReader(catalogJSON))
	if err != nil {
		panic(err) // The file is part of the app.
	}
	return catalog.Plugins
})

// Builtin returns the plugins that are part of the app, in a language of it.
func Builtin(language string) []Service {
	var services []Service
	for _, draft := range builtin() {
		versions := draft.Versions()
		plugin, ok := versions[language]
		if !ok {
			plugin = versions[plugincatalog.DefaultLanguage]
		}
		services = append(services, Service{plugin})
	}
	return services
}

// Repository is the Git repository with the Skills, or empty for a service
// without any.
func (s Service) Repository() string {
	if s.Source == nil {
		return ""
	}
	return s.Source.Repository
}

// ReadOnlyOption reports whether the service itself can refuse every change.
func (s Service) ReadOnlyOption() bool {
	return len(s.ReadOnlyQuery) > 0 || len(s.ReadOnlyHeaders) > 0 || s.ReadOnlyEndpoint != ""
}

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
	endpoint := cmp.Or(s.ReadOnlyEndpoint, s.Endpoint)
	address, err := url.Parse(endpoint)
	if err != nil || len(s.ReadOnlyQuery) == 0 {
		return endpoint, headers
	}
	query := address.Query()
	for name, value := range s.ReadOnlyQuery {
		query.Set(name, value)
	}
	address.RawQuery = query.Encode()
	return address.String(), headers
}

// Host is the service's address in a connection.
func (s Service) Host() string {
	address, err := url.Parse(s.Endpoint)
	if err != nil {
		return ""
	}
	return address.Hostname()
}

// Origin is the scheme and host of the MCP server.
func (s Service) Origin() string {
	address, err := url.Parse(s.Endpoint)
	if err != nil {
		return ""
	}
	return address.Scheme + "://" + address.Host
}

// Serves reports whether an MCP server at address, or started with command,
// reaches this service.
func (s Service) Serves(address string, command []string) bool {
	if parsed, err := url.Parse(address); err == nil && address != "" {
		return strings.EqualFold(parsed.Hostname(), s.Host())
	}
	return slices.ContainsFunc(command, s.namesHost) || slices.ContainsFunc(s.Programs, func(program string) bool {
		return runsProgram(command, program)
	})
}

// namesHost reports whether word holds an address of the service's own server,
// as a local bridge to it is given. The address may end with the host.
func (s Service) namesHost(word string) bool {
	_, rest, found := strings.Cut(word, "//"+s.Host())
	return found && (rest == "" || strings.ContainsAny(rest[:1], "/?#:\"' "))
}

// runsProgram reports whether command starts program. A program that is known by
// its name alone can be anywhere in a word, as in the path of a package. One with
// arguments, such as "railway mcp", is a general tool that is an MCP server only
// with them, so the words have to match.
func runsProgram(command []string, program string) bool {
	name, arguments, general := strings.Cut(program, " ")
	if !general {
		return slices.ContainsFunc(command, func(word string) bool { return strings.Contains(word, program) })
	}
	// A shell gets the whole command in one word.
	words := strings.Fields(strings.Join(command, " "))
	wanted := strings.Fields(arguments)
	for i, word := range words {
		// The path can be of another system, for an agent on an SSH host.
		base := word[strings.LastIndexAny(word, `/\`)+1:]
		rest := words[i+1:]
		if strings.TrimSuffix(strings.ToLower(base), ".exe") == name && len(rest) >= len(wanted) && slices.Equal(rest[:len(wanted)], wanted) {
			return true
		}
	}
	return false
}
