package platform

import (
	"net/url"
	"strconv"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// remoteEditorSchemes are the editors that open files over SSH by themselves,
// with the scheme of their links.
var remoteEditorSchemes = map[string]string{
	"cursor": "cursor", "vscode": "vscode", "vscode-insiders": "vscode-insiders", "vscodium": "vscodium", "zed": "zed",
}

// RemoteEditorURL links to a path on an SSH host, for the editor to connect to
// with the person's own SSH settings. It returns nothing for an application
// that cannot, and for a host such a link cannot describe.
func RemoteEditorURL(id string, target c.SSHTarget, path string, file bool) string {
	scheme := remoteEditorSchemes[id]
	if scheme == "" || path == "" {
		return ""
	}
	path = strings.ReplaceAll(path, `\`, "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	host, user, port := target.Host, target.Username, target.Port
	if target.Source == "ssh-config" && target.ConfigHost != nil && *target.ConfigHost != "" {
		// The name in the SSH config carries its other settings along.
		host, user, port = *target.ConfigHost, "", 22
	} else if target.IdentityFile != nil || target.IdentityAgent != nil || target.ProxyCommand != nil || target.ProxyJump != nil {
		return ""
	}
	if host == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host+user, "/?#@+:[]% ") {
		return ""
	}
	if user != "" {
		user += "@"
	}
	escaped := (&url.URL{Path: path}).EscapedPath()
	if id == "zed" {
		if port != 22 {
			host += ":" + strconv.Itoa(port)
		}
		return scheme + "://ssh/" + user + host + escaped
	}
	// These editors take a port only from the SSH config.
	if port != 22 {
		return ""
	}
	link := scheme + "://vscode-remote/ssh-remote+" + url.QueryEscape(user+host) + strings.ReplaceAll(escaped, ":", "%3A")
	if file {
		// Without a position the path opens as a folder.
		return link + ":1:1"
	}
	return link + "?windowId=_blank"
}
