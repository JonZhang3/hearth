package contracts

import (
	"encoding/json"
	"strings"

	whatwg "github.com/nlnwa/whatwg-url/url"
)

// ParseWorkspaceTab applies the original union in order. A valid Terminal takes
// precedence over a placeholder status; an invalid Terminal can still recover as
// an explicit placeholder with its entire unknown payload retained.
func ParseWorkspaceTab(data []byte) (WorkspaceTab, error) {
	o := readSchemaObject(data)
	kind := o.text("kind", 1, -1)
	if kind == "terminal" {
		if tab, err := ParseTerminalTab(data); err == nil {
			return tab, nil
		}
	}
	var status string
	_ = json.Unmarshal(o.fields["status"], &status)
	if status == "placeholder" {
		base := WorkspaceTabBase{ID: o.text("id", 1, -1), Kind: kind, Title: o.text("title", 1, -1), Status: "placeholder", CreatedAt: o.dateTime("createdAt")}
		if o.err != nil {
			return nil, o.err
		}
		for _, key := range []string{"id", "kind", "title", "status", "createdAt"} {
			delete(o.fields, key)
		}
		return PlaceholderTab{WorkspaceTabBase: base, Extra: o.fields}, nil
	}
	var tab WorkspaceTab
	switch kind {
	case "terminal":
		return ParseTerminalTab(data)
	case "file":
		return ParseFileTab(data)
	case "git-diff":
		return ParseGitDiffTab(data)
	case "chat":
		tab = &ChatTab{WorkspaceTabBase: o.tabBase("chat", true), WorkspaceID: o.text("workspaceId", 1, -1), ThreadID: o.text("threadId", 1, -1)}
	case "subagent":
		tab = &SubagentTab{WorkspaceTabBase: o.tabBase("subagent", true), WorkspaceID: o.text("workspaceId", 1, -1), ParentThreadID: o.text("parentThreadId", 1, -1), AgentID: o.text("agentId", 1, -1)}
	case "simulator":
		tab = &SimulatorTab{WorkspaceTabBase: o.tabBase("simulator", true), WorkspaceID: o.text("workspaceId", 1, -1), ThreadID: o.nullableText("threadId", 1, -1)}
	case "browser":
		b := &BrowserTab{WorkspaceTabBase: o.tabBase("browser", true), WorkspaceID: o.text("workspaceId", 1, -1), URL: o.text("url", 1, 16384), ProfileID: o.text("profileId", 1, 128), Zoom: o.number("zoom", .25, 5, false), ColorScheme: o.oneOf("colorScheme", "system", "light", "dark"), FaviconURL: o.faviconURL()}
		v := o.child("viewport")
		b.Viewport.Mode = v.oneOf("mode", "fill", "responsive")
		if b.Viewport.Mode == "responsive" {
			b.Viewport.Width, b.Viewport.Height = int(v.number("width", 320, 3840, true)), int(v.number("height", 240, 2160, true))
		}
		o.accept("viewport", v.err)
		tab = b
	default:
		o.fail("kind", "unknown non-placeholder tab kind")
	}
	if o.err != nil {
		return nil, o.err
	}
	return tab, nil
}

// ECMAScript String.trim excludes NEL but includes BOM, unlike strings.TrimSpace.
func trimSchemaURL(value string) string {
	return strings.Trim(value, "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}
func (o *schemaObject) url(key string, max int) string {
	v := trimSchemaURL(o.text(key, 0, -1))
	if _, err := whatwg.Parse(v); err != nil {
		o.fail(key, "invalid absolute URL")
	}
	n := 0
	for _, r := range v {
		n++
		if r > 0xffff {
			n++
		}
	}
	if n > max {
		o.fail(key, "URL exceeds contract length")
	}
	return v
}
func (o *schemaObject) faviconURL() *string {
	if _, exists := o.fields["faviconUrl"]; !exists {
		return nil
	}
	v := o.url("faviconUrl", 4096)
	lower := strings.ToLower(v)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		o.fail("faviconUrl", "expected HTTP or HTTPS URL")
	}
	return &v
}

func parseWorkspaceBrowser(data []byte) (WorkspaceBrowserState, error) {
	o := readSchemaObject(data)
	if _, exists := o.fields["recentEntries"]; !exists {
		var legacy []json.RawMessage
		if json.Unmarshal(o.fields["recentUrls"], &legacy) == nil && legacy != nil {
			entries := []map[string]string{}
			for _, raw := range legacy {
				var value any
				if json.Unmarshal(raw, &value) == nil {
					if url, ok := value.(string); ok {
						entries = append(entries, map[string]string{"url": url})
					}
				}
			}
			o.fields["recentEntries"], _ = json.Marshal(entries)
		}
	}
	o.defaultValue("recentEntries", `[]`)
	b := WorkspaceBrowserState{PendingReferences: []BrowserPendingReference{}, RecentEntries: []BrowserRecentEntry{}}
	for i, raw := range o.array("pendingReferences", 0, 20) {
		r := readSchemaObject(raw)
		entry := BrowserPendingReference{ID: r.text("id", 1, -1), URL: r.text("url", 0, 16384), Selector: r.text("selector", 1, 4096), TagName: r.text("tagName", 1, 128), Text: r.text("text", 0, 2000), CreatedAt: r.dateTime("createdAt")}
		o.acceptIndex("pendingReferences", i, r.err)
		b.PendingReferences = append(b.PendingReferences, entry)
	}
	for i, raw := range o.array("recentEntries", 0, 20) {
		r := readSchemaObject(raw)
		entry := BrowserRecentEntry{URL: r.url("url", 16384), Title: r.optionalText("title", 1, 512), FaviconURL: r.faviconURL()}
		o.acceptIndex("recentEntries", i, r.err)
		b.RecentEntries = append(b.RecentEntries, entry)
	}
	return b, o.err
}
