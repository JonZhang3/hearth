package main

import (
	"context"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

var (
	chatPathPosition   = regexp.MustCompile(`:(\d+)(?::(\d+))?$`)
	chatPathFragment   = regexp.MustCompile(`(?i)^L(\d+)(?:C(\d+))?$`)
	chatFileExtension  = regexp.MustCompile(`\.[A-Za-z0-9_-]+$`)
	chatFilesystemRoot = regexp.MustCompile(`^/(Applications|Library|System|Users|Volumes|bin|dev|etc|home|opt|private|proc|root|run|sbin|srv|sys|tmp|usr|var)(/|$)`)
)

type chatPathTarget struct {
	full, relative string
	line, column   int
	inside         bool
}

func (d *desktop) chatWorkspacePath(workspace string) string {
	if d.data != nil {
		for _, project := range d.data.Projects {
			for _, candidate := range project.Workspaces {
				if candidate.ID == workspace {
					return candidate.Path
				}
			}
		}
	}
	return ""
}

// Only a local Workspace may hand an absolute path to the desktop shell.
func (d *desktop) chatWorkspaceIsLocal(workspace string) bool {
	for _, project := range d.data.Projects {
		for _, candidate := range project.Workspaces {
			if candidate.ID != workspace {
				continue
			}
			if candidate.BindingID == nil {
				return true
			}
			if project.HostBindings != nil {
				for _, binding := range *project.HostBindings {
					if binding.ID == *candidate.BindingID {
						return binding.Host.Kind == "local"
					}
				}
			}
			return false
		}
	}
	return false
}

// resolveChatPath interprets explicit Markdown destinations and trusted path
// fields. The runtime still checks Workspace ownership and symlink boundaries.
func resolveChatPath(value, root string, destination bool) (chatPathTarget, bool) {
	var target chatPathTarget
	value = strings.TrimSpace(value)
	if destination && strings.HasPrefix(value, "//") {
		return target, false
	}
	var location []string
	if destination {
		if i := strings.IndexByte(value, '#'); i >= 0 {
			location = chatPathFragment.FindStringSubmatch(value[i+1:])
			value = value[:i]
		}
		value, _, _ = strings.Cut(value, "?")
		if strings.HasPrefix(strings.ToLower(value), "file:") {
			fileURL, err := url.Parse(value)
			if err != nil || fileURL.User != nil || fileURL.Host != "" && !strings.EqualFold(fileURL.Host, "localhost") || !strings.HasPrefix(fileURL.Path, "/") {
				return target, false
			}
			value = fileURL.EscapedPath()
		}
		var err error
		value, err = url.PathUnescape(value)
		if err != nil {
			return target, false
		}
	}
	if destination && !filepath.IsAbs(value) && strings.Contains(strings.SplitN(value, "/", 2)[0], ":") {
		suffix := chatPathPosition.FindStringSubmatchIndex(value)
		if suffix == nil || !chatFileExtension.MatchString(value[:suffix[0]]) {
			return target, false
		}
	}
	if suffix := chatPathPosition.FindStringSubmatchIndex(value); suffix != nil {
		if location == nil {
			location = chatPathPosition.FindStringSubmatch(value)
		}
		value = value[:suffix[0]]
	}
	if value == "" || strings.ContainsAny(value, "\x00\r\n") {
		return target, false
	}
	if runtime.GOOS == "windows" && len(value) > 3 && value[0] == '/' && value[2] == ':' {
		value = value[1:]
	}
	value = filepath.FromSlash(value)
	if !filepath.IsAbs(value) && (!c.ValidFileRelativePath(value) || strings.Contains(value, ":")) {
		return target, false
	}
	if location != nil {
		if line, err := strconv.Atoi(location[1]); err == nil {
			target.line = line
		}
		if column, err := strconv.Atoi(location[2]); err == nil {
			target.column = column
		}
	}
	if !filepath.IsAbs(value) {
		if root == "" {
			return target, false
		}
		value = filepath.Join(root, value)
	}
	target.full = filepath.Clean(value)
	if root != "" {
		if rel, err := filepath.Rel(root, target.full); err == nil && filepath.IsLocal(rel) {
			target.relative = filepath.ToSlash(rel)
			target.inside = true
			if target.relative == "." {
				target.relative = ""
			}
		}
	}
	return target, true
}

func chatInlineLooksLikePath(value, root string) bool {
	if value == "." || strings.HasPrefix(value, "./") || strings.HasPrefix(value, "file:") {
		return true
	}
	if strings.HasPrefix(value, "/") {
		return chatFilesystemRoot.MatchString(value) || root != "" && (value == root || strings.HasPrefix(value, root+"/"))
	}
	plain := chatPathPosition.ReplaceAllString(value, "")
	if strings.ContainsAny(plain, " \r\n\t*?[]{}") {
		return false
	}
	if plain != value {
		return !strings.Contains(plain, ":")
	}
	return chatFileExtension.MatchString(plain) || strings.HasSuffix(plain, "/")
}

func (d *desktop) chatLinkError(err error) {
	d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.files"), u.ToastOptions{})
	d.window.Invalidate()
}

func (d *desktop) openChatPath(workspace string, target chatPathTarget) {
	if d.data == nil || d.data.Session == nil || d.data.Session.WorkspaceID != workspace {
		return
	}
	local := d.chatWorkspaceIsLocal(workspace)
	if !target.inside {
		if !local {
			d.toasts.Show(u.ToastError, d.tr.ChatFileLinkNotFound(), u.ToastOptions{})
			d.window.Invalidate()
			return
		}
		// External references do not carry a read grant. Reveal the item
		// without opening it with an arbitrary system handler.
		mygo.Shell.ShowItemInFolder(target.full)
		return
	}
	go func() {
		var file *c.NativeFileTarget
		var err error
		ctx := context.Background()
		if local {
			file, err = d.client.FileTarget(ctx, workspace, target.relative, "open")
		} else {
			// Resolve through the relay without treating the remote path as local.
			file = &c.NativeFileTarget{Kind: "directory"}
			if target.relative != "" {
				parent := path.Dir(target.relative)
				if parent == "." {
					parent = ""
				}
				var entries []c.DirectoryEntry
				entries, err = d.client.ListDirectory(ctx, workspace, parent)
				if err == nil {
					file.Kind = ""
					for _, entry := range entries {
						if entry.RelativePath == target.relative {
							file.Kind = entry.Kind
							break
						}
					}
				}
			}
		}
		mygo.RunOnMain(func() {
			if d.data == nil || d.data.Session == nil || d.data.Session.WorkspaceID != workspace {
				return
			}
			if err != nil {
				d.chatLinkError(err)
				return
			}
			switch file.Kind {
			case "directory":
				if local {
					if err := mygo.Shell.OpenPath(file.AbsolutePath); err != nil {
						d.chatLinkError(err)
					}
				} else {
					d.openChatRemoteDirectory(target.relative)
				}
			case "file", "symlink":
				d.openExplorerFileAt(d.explorerView(), target.relative, target.line, target.column)
			default:
				d.toasts.Show(u.ToastError, d.tr.ChatFileLinkNotFound(), u.ToastOptions{})
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) chatWebsiteLink(ctx *n.Context, workspace, href, label string, streaming, replaceable bool) bool {
	return d.chatWebsiteLinkBody(ctx, workspace, href, label, streaming, replaceable, nil)
}

func (d *desktop) chatWebsiteLinkBody(ctx *n.Context, workspace, href, label string, streaming, replaceable bool, body func()) bool {
	parsed, err := url.Parse(href)
	if err != nil || parsed.User != nil {
		return false
	}
	website := validBrowserURL(href) && href != blankBrowserPage
	if !website && ((parsed.Scheme != "mailto" || parsed.Opaque == "") && (parsed.Scheme != "tel" || parsed.Opaque == "")) {
		return false
	}
	e := n.Text(ctx, "")
	title := href
	if body != nil {
		e.Label(label).Children(body)
	} else {
		bounds := e.Bounds()
		width, height := ctx.Size()
		visible := bounds.W > 0 && bounds.H > 0 && bounds.X < width && bounds.X+bounds.W > 0 &&
			bounds.Y < height && bounds.Y+bounds.H > 0
		if bounds.W == 0 {
			ctx.AnimationFrame()
		}
		display, tooltip, favicon := d.chatWebsitePresentation(href, label, visible, streaming || !replaceable)
		title = tooltip
		d.chatInlineLinkContent(ctx, e, display, favicon, icons.Get("LinkSquare01Icon", false), d.theme.Tokens.Color("muted-foreground"))
	}
	d.styleChatInlineLink(ctx, e, title)
	inApp := website && d.browser.canOpenLinks()
	open := func() {
		if d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == workspace {
			d.createBrowserAt(href)
		}
	}
	external := func() {
		if err := mygo.Shell.OpenExternal(href); err != nil {
			d.chatLinkError(err)
		}
	}
	e.ContextMenu(func(m *n.Menu) {
		if m.Item(d.tr.ChatLinkOpenInAppBrowser()).Disabled(!inApp).Chosen() {
			open()
		}
		if m.Item(d.tr.BrowserOpenInSystemBrowser()).Chosen() {
			external()
		}
		m.Separator()
		if m.Item(d.tr.ChatLinkCopyLink()).Chosen() {
			mygo.Clipboard.WriteText(href)
		}
	})
	if e.Clicked() {
		if inApp && e.ClickModifiers()&n.Cmd == 0 {
			open()
		} else {
			external()
		}
	}
	return true
}

func (d *desktop) styleChatInlineLink(ctx *n.Context, e n.Element, title string) {
	t := d.theme
	e.Role(n.RoleLink).Focusable().Cursor(n.CursorPointer).TextColor(t.Tokens.Color("primary"))
	if e.Hovered() || e.FocusVisible() {
		e.DottedUnderline().UnderlineOffset(t.UIFontSize * .16)
	}
	e.FocusRingColor(t.Tokens.Color("ring"))
	t.Tooltip(ctx, e, title)
}

type chatDirectoryInfo struct {
	directories map[string]bool
	expires     time.Time
	busy        bool
}

// A single parent lookup identifies directory tags for paths without a
// trailing slash. Results are scoped to the owning Workspace.
func (d *desktop) chatDirectory(ctx *n.Context, e n.Element, workspace string, target chatPathTarget) bool {
	if !target.inside || target.relative == "" {
		return target.inside
	}
	bounds := e.Bounds()
	if bounds.W == 0 {
		ctx.AnimationFrame()
		return false
	}
	_, height := ctx.Size()
	if bounds.Y >= height || bounds.Y+bounds.H <= 0 {
		return false
	}
	parent := path.Dir(target.relative)
	if parent == "." {
		parent = ""
	}
	key := [2]string{workspace, parent}
	cache := d.chat.linkDirectories
	if cache == nil {
		cache = make(map[[2]string]*chatDirectoryInfo)
		d.chat.linkDirectories = cache
	}
	entry := cache[key]
	if entry == nil {
		if len(cache) >= 128 {
			var oldest [2]string
			var expires time.Time
			for candidate, item := range cache {
				if !item.busy && (expires.IsZero() || item.expires.Before(expires)) {
					oldest, expires = candidate, item.expires
				}
			}
			if expires.IsZero() {
				return false
			}
			delete(cache, oldest)
		}
		entry = &chatDirectoryInfo{}
		cache[key] = entry
	}
	if !entry.busy && time.Now().After(entry.expires) {
		entry.busy = true
		go func() {
			timeout, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			entries, _ := d.client.ListDirectory(timeout, workspace, parent)
			directories := make(map[string]bool)
			for _, item := range entries {
				if item.Kind == "directory" {
					directories[item.RelativePath] = true
				}
			}
			mygo.RunOnMain(func() {
				entry.directories, entry.busy, entry.expires = directories, false, time.Now().Add(time.Minute)
				d.window.Invalidate()
			})
		}()
	}
	return entry.directories[target.relative]
}

func (d *desktop) chatInlineFile(ctx *n.Context, workspace, label string, target chatPathTarget, mono, directory bool) {
	e := n.Text(ctx, "")
	if mono {
		e.Font(d.theme.CodeFont).FontWeight(500)
	}
	icon, tint := fileicons.Artwork(target.full, d.theme.Tokens.Dark)
	if directory || d.chatDirectory(ctx, e, workspace, target) {
		icon, tint = icons.Get("Folder01Icon", false), d.theme.Tokens.Color("muted-foreground")
	}
	d.chatInlineLinkContent(ctx, e, label, nil, icon, tint)
	d.styleChatInlineLink(ctx, e, chatLinkLocation(target))
	e.ContextMenu(func(m *n.Menu) {
		if m.Item(d.tr.ChatFileLinkOpen()).Chosen() {
			d.openChatPath(workspace, target)
		}
		if m.Item(d.tr.ChatFileLinkCopyFullPath()).Chosen() {
			mygo.Clipboard.WriteText(target.full)
		}
		if target.inside && m.Item(d.tr.ChatFileLinkCopyRelativePath()).Chosen() {
			mygo.Clipboard.WriteText(target.relative)
		}
	})
	if e.Clicked() {
		d.openChatPath(workspace, target)
	}
}

func chatPathDisplay(target chatPathTarget) string {
	if target.inside {
		if target.relative == "" {
			return "."
		}
		return target.relative
	}
	return filepath.ToSlash(target.full)
}

func chatToolPathKind(action, value string) bool {
	return action == "listFiles" || value == "." || strings.HasSuffix(value, "/") || path.Base(value) == ".."
}

// The object shares the link's hit area while the label can wrap with the paragraph.
func (d *desktop) chatInlineLinkContent(ctx *n.Context, link n.Element, label string, image n.ImageSource, icon *n.SVG, tint n.Color) {
	size := d.theme.UIFontSize
	link.Label(label).Children(func() {
		n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: size + 4, ObjectHeight: size - 2, ObjectDescent: 2}).
			AccessHidden(true).DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
			r.W = size
			if image != nil {
				p.Image(image, r, n.Contain)
			} else {
				p.Icon(icon, r, tint)
			}
		})
		n.Text(ctx, "\u2060"+label)
	})
}

func (d *desktop) openChatRemoteDirectory(relative string) {
	view := d.explorerView()
	if view == nil || d.workspaceUnavailable(view.workspace) {
		return
	}
	if relative != "" {
		parts := strings.Split(relative, "/")
		for i := range parts {
			parent := strings.Join(parts[:i+1], "/")
			if !view.expanded[parent] {
				d.toggleExplorer(view, parent)
			}
		}
	}
	d.openWorkspaceTool(view.workspace, "file-explorer")
}
