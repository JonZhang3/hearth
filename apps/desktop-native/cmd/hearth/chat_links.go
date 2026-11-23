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
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

var (
	chatPathPosition       = regexp.MustCompile(`:(\d+)(?::(\d+))?$`)
	chatPathFragment       = regexp.MustCompile(`(?i)^L(\d+)(?:C(\d+))?$`)
	chatDirectoryCandidate = regexp.MustCompile(`^[\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_.-]+)*/?$`)
	chatFileExtension      = regexp.MustCompile(`\.[A-Za-z0-9_-]+$`)
	chatFilesystemRoot     = regexp.MustCompile(`^/(Applications|Library|System|Users|Volumes|bin|dev|etc|home|opt|private|proc|root|run|sbin|srv|sys|tmp|usr|var)(/|$)`)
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
	host, ok := d.chatWorkspaceHost(workspace)
	return ok && host.Kind == "local"
}

func (d *desktop) chatWorkspaceHost(workspace string) (c.ExecutionHost, bool) {
	if d.data != nil {
		for _, project := range d.data.Projects {
			for _, candidate := range project.Workspaces {
				if candidate.ID != workspace {
					continue
				}
				if candidate.BindingID == nil {
					return c.ExecutionHost{Kind: "local"}, true
				}
				if binding := workspaceBinding(project, candidate); binding != nil {
					return binding.Host, true
				}
				return c.ExecutionHost{}, false
			}
		}
	}
	return c.ExecutionHost{}, false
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
		d.openExternalChatFile(workspace, target, "")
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
				// Directory tags identify a location without opening a file or the system shell.
				return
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
	e.Role(n.RoleLink).Focusable().Cursor(t.ActionCursor(false)).TextColor(t.Tokens.Color("primary"))
	if e.Hovered() || e.FocusVisible() {
		e.DottedUnderline().UnderlineOffset(t.UIFontSize * .16)
	}
	e.FocusRingColor(t.Tokens.Color("ring"))
	t.Tooltip(ctx, e, title)
}

type chatDirectoryInfo struct {
	kinds   map[string]string
	expires time.Time
	busy    bool
}

// A single parent lookup identifies directory tags for paths without a
// trailing slash. Results are scoped to the owning Workspace.
func (d *desktop) chatPathKind(ctx *n.Context, e n.Element, workspace string, target chatPathTarget) string {
	if !target.inside || target.relative == "" {
		if target.inside {
			return "directory"
		}
		return ""
	}
	bounds := e.Bounds()
	if bounds.W == 0 {
		ctx.AnimationFrame()
		return ""
	}
	_, height := ctx.Size()
	if bounds.Y >= height || bounds.Y+bounds.H <= 0 {
		return ""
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
				return ""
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
			entries, err := d.client.ListDirectory(timeout, workspace, parent)
			var kinds map[string]string
			if err == nil {
				kinds = make(map[string]string, len(entries))
				for _, item := range entries {
					kinds[item.RelativePath] = item.Kind
				}
			}
			mygo.RunOnMain(func() {
				entry.kinds, entry.busy, entry.expires = kinds, false, time.Now().Add(time.Minute)
				d.window.Invalidate()
			})
		}()
	}
	if entry.kinds != nil {
		if kind, ok := entry.kinds[target.relative]; ok {
			return kind
		}
		return "missing"
	}
	return ""
}

func (d *desktop) chatInlineFile(ctx *n.Context, workspace, label string, target chatPathTarget, mono, directory bool) {
	e := n.Text(ctx, "")
	d.chatInlineFileLabel(ctx, e, workspace, label, target, mono, directory, d.chatPathKind(ctx, e, workspace, target))
}

func (d *desktop) chatInlineFileLabel(ctx *n.Context, e n.Element, workspace, label string, target chatPathTarget, mono, directory bool, kind string) {
	if mono {
		e.Font(d.theme.CodeFont).FontWeight(500)
	}
	icon, tint := fileicons.Artwork(target.full, d.theme.Tokens.Dark)
	directory = directory || kind == "directory"
	unavailable := directory || kind == "missing"
	if directory {
		icon, tint = icons.Get("Folder01Icon", false), d.theme.Tokens.Color("muted-foreground")
	}
	d.chatInlineLinkContent(ctx, e, label, nil, icon, tint)
	d.styleChatInlineLink(ctx, e, chatLinkLocation(target))
	if unavailable {
		e.AccessDisabled(true).Cursor(n.CursorDefault)
	}
	menu := n.Local(e, "file-actions", func() u.ContextMenuState { return u.ContextMenuState{} })
	action := d.theme.SecondaryContextMenuDynamic(ctx, menu, e, func(bool) []u.ContextMenuAction {
		items := []u.ContextMenuAction{{ID: "open", Label: d.tr.ChatFileLinkOpen(), Disabled: unavailable, Icon: "File01Icon"}}
		if !unavailable && d.data != nil && d.chatWorkspaceIsLocal(workspace) {
			items = append(items, d.explorerOpenInActions()...)
		}
		if items[len(items)-1].ID != "" {
			items = append(items, u.ContextMenuAction{})
		}
		if target.inside {
			items = append(items, u.ContextMenuAction{ID: "relative", Label: d.tr.ChatFileLinkCopyRelativePath(), Icon: "CopyLinkIcon"})
		}
		return append(items, u.ContextMenuAction{ID: "absolute", Label: d.tr.ChatFileLinkCopyFullPath(), Icon: "CopyLinkIcon"})
	})
	switch action {
	case "open":
		d.openChatPath(workspace, target)
	case "relative":
		mygo.Clipboard.WriteText(target.relative)
	case "absolute":
		mygo.Clipboard.WriteText(target.full)
	default:
		if strings.HasPrefix(action, "open:") && d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == workspace && d.chatWorkspaceIsLocal(workspace) {
			if target.inside {
				d.explorerAction(d.explorerView(), &c.DirectoryEntry{RelativePath: target.relative, Kind: kind}, action)
			} else {
				d.openExternalChatFile(workspace, target, strings.TrimPrefix(action, "open:"))
			}
		}
	}
	if e.Clicked() && !unavailable {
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

func (d *desktop) openExternalChatFile(workspace string, target chatPathTarget, application string) {
	tab := d.data.Session.ActiveTabID
	visible := func() bool {
		if d.data == nil || d.data.Session == nil || tab == nil || d.workspaceUnavailable(workspace) {
			return false
		}
		session := d.data.Session
		return session.WorkspaceID == workspace && session.ActiveTabID != nil && *session.ActiveTabID == *tab
	}
	tr := d.tr
	go func() {
		ctx := context.Background()
		input := c.ExternalChatFileRequest{WorkspaceID: workspace, Path: target.full}
		var candidate c.ExternalChatFileCandidate
		if err := d.client.Request(ctx, "files.external.prepare", input, &candidate); err != nil {
			mygo.RunOnMain(func() {
				if visible() {
					d.chatLinkError(err)
				}
			})
			return
		}
		input.Ticket = candidate.Ticket
		folder := filepath.Dir(candidate.Path)
		var active, allowed bool
		mygo.RunOnMain(func() {
			active = visible()
			for _, root := range d.chat.externalFolders[workspace] {
				if relative, e := filepath.Rel(root, folder); e == nil && filepath.IsLocal(relative) {
					allowed = true
					break
				}
			}
		})
		abandon := func() { _ = d.client.Request(ctx, "files.external.cancel", input, nil) }
		if !active {
			abandon()
			return
		}
		if !allowed {
			result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: d.window, Type: mygo.MessageWarning, Title: tr.NativeDialogsExternalFileAccessTitle(), Message: tr.NativeDialogsExternalFileAccessMessage(), Detail: strconv.QuoteToGraphic(candidate.Path) + "\n" + strconv.QuoteToGraphic(folder) + "\n\n" + tr.NativeDialogsExternalFileAccessDuration(), Buttons: []string{tr.CommonConfirm(), tr.CommonCancel()}, CancelButton: 1})
			if err != nil || result.Button != 0 {
				abandon()
				if err != nil {
					mygo.RunOnMain(func() {
						if visible() {
							d.chatLinkError(err)
						}
					})
				}
				return
			}
		}
		mygo.RunOnMain(func() {
			if !visible() {
				go abandon()
				return
			}
			confirm := func(ctx context.Context, id string) error {
				input.FileTabID = id
				err := d.client.Request(ctx, "files.external.confirm", input, nil)
				if err == nil && !allowed {
					mygo.RunOnMain(func() {
						if !visible() {
							return
						}
						if d.chat.externalFolders == nil {
							d.chat.externalFolders = map[string][]string{}
						}
						d.chat.externalFolders[workspace] = append(d.chat.externalFolders[workspace], folder)
					})
				}
				return err
			}
			if application == "" {
				d.openLinkedFile(workspace, c.NativeTerminalLink{Kind: "file", Path: candidate.Path, Line: target.line, Column: target.column}, visible, confirm)
				return
			}
			go func() {
				// Use a short-lived grant so the Runtime rechecks the approved file before launch.
				id := uuid.NewString()
				err := confirm(ctx, id)
				if err == nil {
					grant := c.NativeTerminalRequest{WorkspaceID: workspace, FileTabID: id, ExpectedPath: candidate.Path}
					defer func() { _ = d.client.Request(ctx, "nativeTerminal.link.close", grant, nil) }()
					var path string
					err = d.client.Request(ctx, "nativeTerminal.link.system", grant, &path)
					if err == nil {
						mygo.RunOnMain(func() { active = visible() })
						if active {
							err = platform.OpenFileWith(ctx, path, application)
						}
					}
				}
				if err != nil {
					mygo.RunOnMain(func() {
						if visible() {
							d.chatLinkError(err)
						}
					})
				}
			}()
		})
	}()
}
