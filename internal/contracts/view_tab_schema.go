package contracts

import (
	"encoding/json"
	"strings"

	whatwg "github.com/nlnwa/whatwg-url/url"
)

// ParseViewTab applies the original union in order. A valid Terminal takes
// precedence over a placeholder status; an invalid Terminal can still recover as
// an explicit placeholder with its entire unknown payload retained.
func ParseViewTab(data []byte) (ViewTab, error) {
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
		base := ViewTabBase{ID: o.text("id", 1, -1), Kind: kind, Title: o.text("title", 1, -1), Status: "placeholder", CreatedAt: o.dateTime("createdAt")}
		if o.err != nil {
			return nil, o.err
		}
		for _, key := range []string{"id", "kind", "title", "status", "createdAt"} {
			delete(o.fields, key)
		}
		return PlaceholderTab{ViewTabBase: base, Extra: o.fields}, nil
	}
	var tab ViewTab
	switch kind {
	case "terminal":
		return ParseTerminalTab(data)
	case "file":
		return ParseFileTab(data)
	case "git-diff":
		return ParseGitDiffTab(data)
	case "chat":
		tab = &ChatTab{ViewTabBase: o.tabBase("chat", true), WorktreeID: o.text("worktreeId", 1, -1), ThreadID: o.text("threadId", 1, -1)}
	case "pasted-text":
		tab = &PastedTextTab{ViewTabBase: o.tabBase("pasted-text", true), WorktreeID: o.text("worktreeId", 1, -1), ThreadID: o.text("threadId", 1, -1), PasteID: o.text("pasteId", 1, -1)}
	case "subagent":
		agents := &SubagentTab{ViewTabBase: o.tabBase("subagent", true), WorktreeID: o.text("worktreeId", 1, -1), ParentThreadID: o.text("parentThreadId", 1, -1), AgentID: o.text("agentId", 0, -1)}
		if _, exists := o.fields["hearthmates"]; exists {
			agents.Hearthmates = o.boolean("hearthmates")
		}
		tab = agents
	case "side-chat":
		tab = &SideChatTab{ViewTabBase: o.tabBase("side-chat", true), WorktreeID: o.text("worktreeId", 1, -1), ParentThreadID: o.text("parentThreadId", 1, -1), ThreadID: o.text("threadId", 0, -1)}
	case "simulator":
		simulator := &SimulatorTab{ViewTabBase: o.tabBase("simulator", true), WorktreeID: o.text("worktreeId", 1, -1), ThreadID: o.nullableText("threadId", 1, -1)}
		if device := o.optionalText("deviceId", 1, 128); device != nil {
			simulator.DeviceID = *device
		}
		tab = simulator
	case "browser":
		b := &BrowserTab{ViewTabBase: o.tabBase("browser", true), WorktreeID: o.text("worktreeId", 1, -1), URL: o.text("url", 1, 16384), ProfileID: o.text("profileId", 1, 128), Zoom: o.number("zoom", .25, 5, false), ColorScheme: o.oneOf("colorScheme", "system", "light", "dark"), FaviconURL: o.faviconURL()}
		v := o.child("viewport")
		b.Viewport.Mode = v.oneOf("mode", "fill", "responsive", BrowserViewportModeDevice)
		_, hasWidth := v.fields["width"]
		_, hasHeight := v.fields["height"]
		switch {
		case b.Viewport.Mode == "responsive":
			b.Viewport.Width, b.Viewport.Height = int(v.number("width", 320, 3840, true)), int(v.number("height", 240, 2160, true))
		case b.Viewport.Mode == BrowserViewportModeDevice || (hasWidth && hasHeight):
			b.Viewport.Width = int(v.number("width", BrowserViewportMinSize, BrowserViewportMaxSize, true))
			b.Viewport.Height = int(v.number("height", BrowserViewportMinSize, BrowserViewportMaxSize, true))
			if id := v.optionalText("presetId", 1, 64); id != nil {
				b.Viewport.PresetID = *id
			}
			if _, exists := v.fields["scalePercent"]; exists {
				b.Viewport.ScalePercent = int(v.number("scalePercent", 0, 200, true))
			}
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

func parseViewBrowser(data []byte) (ViewBrowserState, error) {
	o := readSchemaObject(data)
	o.defaultValue("recentEntries", `[]`)
	b := ViewBrowserState{PendingReferences: []BrowserPendingReference{}, RecentEntries: []BrowserRecentEntry{}}
	if _, present := o.fields["profileScopeId"]; present {
		b.ProfileScopeID = o.uuid("profileScopeId")
	}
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
