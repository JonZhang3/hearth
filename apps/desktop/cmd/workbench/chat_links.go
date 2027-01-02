package main

import (
	"context"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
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
	chatElidedPath         = regexp.MustCompile(`(?:\.{3}|…)(?:[/\\]|$)`)
	chatFilesystemRoot     = regexp.MustCompile(`^/(Applications|Library|System|Users|Volumes|bin|dev|etc|home|opt|private|proc|root|run|sbin|srv|sys|tmp|usr|var)(/|$)`)
)

type chatPathTarget struct {
	full, relative string
	line, column   int
	inside         bool
}

func (d *desktop) chatWorktreePath(worktree string) string {
	if d.data != nil {
		for _, project := range d.data.Projects {
			for _, candidate := range project.Worktrees {
				if candidate.ID == worktree {
					return candidate.Path
				}
			}
		}
	}
	return ""
}

// Only a local Worktree may hand an absolute path to the desktop shell.
func (d *desktop) chatWorktreeIsLocal(worktree string) bool {
	host, ok := d.chatWorktreeHost(worktree)
	return ok && host.Kind == "local"
}

func (d *desktop) chatWorktreeHost(worktree string) (c.ExecutionHost, bool) {
	project, candidate := d.worktreeByID(worktree)
	switch {
	case candidate == nil:
		return c.ExecutionHost{}, false
	case candidate.BindingID == nil:
		return c.ExecutionHost{Kind: "local"}, true
	}
	if binding := worktreeBinding(*project, *candidate); binding != nil {
		return binding.Host, true
	}
	return c.ExecutionHost{}, false
}

// resolveChatPath interprets explicit Markdown destinations and trusted path
// fields. The runtime still checks Worktree ownership and symlink boundaries.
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
	// The Worktree may be on a host with another system, whose absolute paths are none here.
	foreign := root != "" && !filepath.IsAbs(root)
	if foreign {
		if len(value) > 3 && value[0] == '/' && value[2] == ':' {
			value = value[1:]
		}
		if relative, inside := c.RelativeHostPath(root, value); inside {
			value = relative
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
	// Markdown often abbreviates paths in prose. Check before cleaning so a
	// parent segment cannot erase the evidence that part of the target is missing.
	if destination && chatElidedPath.MatchString(value) {
		return target, false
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
	if foreign && !filepath.IsAbs(value) {
		target.inside = true
		if target.relative = path.Clean(filepath.ToSlash(value)); target.relative == "." {
			target.relative = ""
		}
		target.full = c.JoinHostPath(root, target.relative)
		return target, true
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

// chatInlineIsURL reports whether inline code as a whole is a web address, by the
// characters RFC 3986 allows in one. Brackets belong to an IPv6 host only.
func chatInlineIsURL(value string) bool {
	if value == blankBrowserPage || !validBrowserURL(value) || strings.ContainsAny(value, " \t\r\n<>{}|\\^`\"") {
		return false
	}
	address, err := url.Parse(value)
	return err == nil && address.User == nil && !strings.ContainsAny(address.Path, "[]")
}

func chatInlineLooksLikePath(value, root string) bool {
	if value == "." || strings.HasPrefix(value, "./") || strings.HasPrefix(value, "file:") {
		return true
	}
	if strings.HasPrefix(value, "/") {
		return chatFilesystemRoot.MatchString(value) || root != "" && (value == root || strings.HasPrefix(value, root+"/"))
	}
	if root != "" && !filepath.IsAbs(root) {
		if _, inside := c.RelativeHostPath(root, value); inside {
			return true
		}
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

// openChatPath opens a path from a Chat in the right Sidebar, so the Chat stays
// in view.
func (d *desktop) openChatPath(worktree string, target chatPathTarget) {
	link := c.TerminalLink{Kind: "file", Path: target.full, Line: target.line}
	d.openChatPathWithAction(worktree, target, d.linkClickAction(link, d.chatWorktreeIsLocal(worktree)))
}

// Capture the visible tab before the Runtime lookup. Tab selection may still
// be waiting for persistence when the user clicks, or change before it returns.
func (d *desktop) beginChatPathOpen(worktree string, navigate bool) func() bool {
	origin := d.presentedChatView()
	if origin == nil || origin.WorktreeID != worktree || origin.ActiveTabID == nil {
		return nil
	}
	viewID, tabID := origin.ViewID, *origin.ActiveTabID
	if navigate {
		d.chat.pathNavigation++
	}
	sequence := d.chat.pathNavigation
	return func() bool {
		current := d.presentedChatView()
		return (!navigate || sequence == d.chat.pathNavigation) && current != nil && current.WorktreeID == worktree && current.ViewID == viewID && optionalID(current.ActiveTabID) == tabID
	}
}

func (d *desktop) openChatPathWithAction(worktree string, target chatPathTarget, action string) {
	local := d.chatWorktreeIsLocal(worktree)
	if action == "openSystem" && !local {
		return
	}
	checkout := worktree
	if beside, relative := d.panelFolderPath(target); beside != "" {
		checkout, target.relative, target.inside = beside, relative, true
	}
	if !target.inside {
		if !local {
			d.toasts.Show(u.ToastError, d.tr.ChatFileLinkNotFound(), u.ToastOptions{})
			d.window.Invalidate()
			return
		}
		d.openExternalChatFile(worktree, target, action, true)
		return
	}
	visible := d.beginChatPathOpen(worktree, action == "openLink" || action == "openBrowser")
	if visible == nil {
		return
	}
	go func() {
		var file *c.NativeFileTarget
		var err error
		ctx := context.Background()
		if local {
			purpose := "open"
			if action == "openSystem" {
				purpose = "system"
			}
			file, err = d.client.FileTarget(ctx, checkout, target.relative, purpose)
		} else {
			// Resolve through the relay without treating the remote path as local.
			file = &c.NativeFileTarget{Kind: "directory", RelativePath: target.relative}
			if target.relative != "" {
				parent := path.Dir(target.relative)
				if parent == "." {
					parent = ""
				}
				var entries []c.DirectoryEntry
				entries, err = d.client.ListDirectory(ctx, worktree, parent)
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
			if !visible() {
				return
			}
			if err != nil {
				d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
				return
			}
			if action == "openSystem" {
				switch file.Kind {
				case "reveal":
					mygo.Shell.ShowItemInFolder(file.AbsolutePath)
				case "file", "directory":
					if err := mygo.Shell.OpenPath(file.AbsolutePath); err != nil {
						d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
					}
				default:
					d.toasts.Show(u.ToastError, d.tr.ChatFileLinkNotFound(), u.ToastOptions{})
					d.window.Invalidate()
				}
				return
			}
			if page := localPageURL(file.AbsolutePath); action == "openBrowser" && file.Kind == "file" && page != "" {
				d.createBrowserAt(page)
				return
			}
			switch file.Kind {
			case "directory":
				d.showPanelCheckout(checkout)
				d.openViewTool(worktree, "file-explorer")
				if file.RelativePath != "" {
					d.revealExplorerPath(d.explorerViewOf(checkout), file.RelativePath, visible)
				}
			case "file", "symlink":
				d.openExplorerFileAt(d.explorerViewOf(checkout), target.relative, target.line, target.column, true)
			default:
				d.toasts.Show(u.ToastError, d.tr.ChatFileLinkNotFound(), u.ToastOptions{})
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) chatWebsiteLink(ctx *n.Context, worktree, href, label string, streaming, replaceable bool) bool {
	return d.chatWebsiteLinkBody(ctx, worktree, href, label, streaming, replaceable, nil)
}

func (d *desktop) chatWebsiteLinkBody(ctx *n.Context, worktree, href, label string, streaming, replaceable bool, body func()) bool {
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
		if d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == worktree {
			d.createBrowserAt(href)
		}
	}
	external := func() {
		if website {
			d.openBrowserExternal(worktree, href)
		} else if err := mygo.Shell.OpenExternal(href); err != nil {
			d.toastError(d.tr.ErrorTitlesOpenLink(), err, "userErrors.files")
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
	e.Role(n.RoleLink).Focusable().Cursor(t.ActionCursor(false)).TextColor(t.Tokens.Color("primary-text"))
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

// chatPathKind tells a folder from a file, also without a trailing slash: by one
// listing of the parent in a Worktree, and by the path itself elsewhere on this
// computer. Results are scoped to the owning Worktree.
func (d *desktop) chatPathKind(ctx *n.Context, e n.Element, worktree string, target chatPathTarget) string {
	if beside, relative := d.panelFolderPath(target); beside != "" {
		worktree, target.relative, target.inside = beside, relative, true
	}
	if target.inside && target.relative == "" {
		return "directory"
	}
	if !target.inside && !d.chatWorktreeIsLocal(worktree) {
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
	// A path elsewhere is absolute, so it is never the same key as a parent.
	name, parent := target.full, target.full
	if target.inside {
		name, parent = target.relative, path.Dir(target.relative)
		if parent == "." {
			parent = ""
		}
	}
	key := [2]string{worktree, parent}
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
			var kinds map[string]string
			if target.inside {
				if entries, err := d.client.ListDirectory(timeout, worktree, parent); err == nil {
					kinds = make(map[string]string, len(entries))
					for _, item := range entries {
						kinds[item.RelativePath] = item.Kind
					}
				}
			} else {
				var found c.ExternalChatFileCandidate
				input := c.ExternalChatFileRequest{WorktreeID: worktree, Path: target.full}
				if err := d.client.Request(timeout, "files.external.inspect", input, &found); err == nil {
					if found.Kind == "reveal" {
						found.Kind = "directory"
					}
					kinds = map[string]string{name: found.Kind}
				}
			}
			mygo.RunOnMain(func() {
				entry.kinds, entry.busy, entry.expires = kinds, false, time.Now().Add(time.Minute)
				d.window.Invalidate()
			})
		}()
	}
	if entry.kinds != nil {
		if kind, ok := entry.kinds[name]; ok {
			return kind
		}
		return "missing"
	}
	return ""
}

func (d *desktop) chatInlineFile(ctx *n.Context, state *chatMarkdownState, label string, target chatPathTarget, mono, directory bool) {
	e := n.Text(ctx, "")
	d.chatInlineFileLabel(ctx, e, state.worktree, label, target, mono, directory, d.chatPathKind(ctx, e, state.worktree, target), state.bubble)
}

func (d *desktop) chatInlineFileLabel(ctx *n.Context, e n.Element, worktree, label string, target chatPathTarget, mono, directory bool, kind string, bubble bool) {
	directory = directory || kind == "directory"
	unavailable := kind == "missing"
	if directory && !target.inside {
		// A folder elsewhere opens in the file manager, which reaches only this computer.
		beside, _ := d.panelFolderPath(target)
		unavailable = unavailable || beside == "" && !d.chatWorktreeIsLocal(worktree)
	}
	d.styleChatInlineLink(ctx, e, chatLinkLocation(target))
	if mono && unavailable {
		e.Label(label).TextColor(chatTextColor(d.theme, bubble)).Children(func() {
			n.RichText(ctx, chatCodeSpan(d.theme, bubble, label))
		})
	} else {
		if mono {
			e.Font(d.theme.UIMonospaceFont).FontWeight(500)
		}
		icon, tint := fileicons.Artwork(target.full, d.theme.Tokens.Dark)
		if directory {
			icon, tint = icons.Get("Folder01Icon", false), d.theme.Tokens.Color("muted-foreground")
		}
		d.chatInlineLinkContent(ctx, e, label, nil, icon, tint)
	}
	if unavailable {
		e.AccessDisabled(true).Cursor(n.CursorDefault)
	}
	d.chatPathInteraction(ctx, e, worktree, target, directory, unavailable)
}

func (d *desktop) chatPathInteraction(ctx *n.Context, e n.Element, worktree string, target chatPathTarget, directory, unavailable bool) {
	menu := n.Local(e, "file-actions", func() u.ContextMenuState { return u.ContextMenuState{FitContent: true} })
	action := d.theme.SecondaryContextMenuDynamic(ctx, menu, e, func(bool) []u.ContextMenuAction {
		kind := "file"
		if directory {
			kind = "directory"
		}
		local := d.chatWorktreeIsLocal(worktree)
		items := d.terminalLinkActions(c.TerminalLink{Kind: kind, WorktreeID: worktree, Path: target.full, Line: target.line}, local)
		if beside, _ := d.panelFolderPath(target); directory && !target.inside && beside == "" {
			// Hearth has no view of its own for a folder outside the Project.
			items = slices.DeleteFunc(items, func(item u.ContextMenuAction) bool { return item.ID == "openLink" })
		}
		for i := range items {
			reachable := local || target.inside && items[i].ID != "openSystem"
			items[i].Disabled = items[i].Disabled || unavailable || !reachable
		}
		if !directory && !unavailable && (local || target.inside) {
			items = append(items, d.worktreeOpenInActions(worktree)...)
		}
		if items[len(items)-1].ID != "" {
			items = append(items, u.ContextMenuAction{})
		}
		if target.inside {
			items = append(items, u.ContextMenuAction{ID: "relative", Label: d.tr.ChatFileLinkCopyRelativePath(), Icon: "CopyLinkIcon"})
		}
		return append(items, u.ContextMenuAction{ID: "absolute", Label: d.tr.ChatFileLinkCopyFullPath(), Icon: "CopyLinkIcon"})
	})
	if action == "" && e.Clicked() && !unavailable {
		if shortcuts.MatchPointer(shortcuts.TerminalLink, 0, e.ClickModifiers()) == shortcuts.OpenTerminalLinkInSystem {
			action = "openSystem"
		} else if directory {
			action = "openLink"
		} else {
			d.openChatPath(worktree, target)
		}
	}
	switch action {
	case "openLink", "openBrowser", "openSystem":
		d.openChatPathWithAction(worktree, target, action)
	case "relative":
		mygo.Clipboard.WriteText(chatPathDisplay(target))
	case "absolute":
		mygo.Clipboard.WriteText(target.full)
	default:
		if strings.HasPrefix(action, "open:") && d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == worktree {
			if beside, relative := d.panelFolderPath(target); beside != "" {
				d.explorerAction(d.explorerViewOf(beside), &c.DirectoryEntry{RelativePath: relative, Kind: "file"}, action)
			} else if target.inside {
				d.explorerAction(d.explorerView(), &c.DirectoryEntry{RelativePath: target.relative, Kind: "file"}, action)
			} else if d.chatWorktreeIsLocal(worktree) {
				d.openExternalChatFile(worktree, target, action, true)
			}
		}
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

// openExternalFolder shows a folder outside the Worktree in the file manager.
func (d *desktop) openExternalFolder(folder c.ExternalChatFileCandidate, action string) {
	switch {
	case action == "saveAs" || action == "openHistoryPreview":
		// These act on the content of a file.
		d.toasts.Show(u.ToastError, d.tr.ChatFileLinkNotFound(), u.ToastOptions{})
		d.window.Invalidate()
	case folder.Kind == "reveal":
		mygo.Shell.ShowItemInFolder(folder.Path)
	default:
		if err := mygo.Shell.OpenPath(folder.Path); err != nil {
			d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
		}
	}
}

func (d *desktop) openExternalChatFile(worktree string, target chatPathTarget, action string, sidebar bool) {
	originVisible := d.beginChatPathOpen(worktree, action == "" || action == "openLink" || action == "openBrowser")
	if originVisible == nil {
		return
	}
	visible := func() bool { return originVisible() && !d.worktreeBusy(worktree) }
	// Choosing a file is enough to show it here. Handing it to another
	// application or copying it elsewhere asks first.
	inApp := action == "" || action == "openLink" || action == "openBrowser" || action == "openHistoryPreview"
	tr := d.tr
	go func() {
		ctx := context.Background()
		input := c.ExternalChatFileRequest{WorktreeID: worktree, Path: target.full}
		var candidate c.ExternalChatFileCandidate
		if err := d.client.Request(ctx, "files.external.prepare", input, &candidate); err != nil {
			mygo.RunOnMain(func() {
				if visible() {
					d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
				}
			})
			return
		}
		if candidate.Kind != "file" {
			mygo.RunOnMain(func() {
				if visible() {
					d.openExternalFolder(candidate, action)
				}
			})
			return
		}
		input.Ticket = candidate.Ticket
		folder := filepath.Dir(candidate.Path)
		var active, allowed bool
		mygo.RunOnMain(func() {
			active = visible()
			if root := d.chatWorktreePath(worktree); action == "saveAs" && target.inside && root != "" {
				relative, e := filepath.Rel(root, candidate.Path)
				allowed = e == nil && filepath.IsLocal(relative)
			}
			for _, root := range d.chat.externalFolders[worktree] {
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
		if !allowed && !inApp {
			result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: d.window, Type: mygo.MessageWarning, Title: tr.NativeDialogsExternalFileAccessTitle(), Message: tr.NativeDialogsExternalFileAccessMessage(), Detail: strconv.QuoteToGraphic(candidate.Path) + "\n" + strconv.QuoteToGraphic(folder) + "\n\n" + tr.NativeDialogsExternalFileAccessDuration(), Buttons: []string{tr.CommonConfirm(), tr.CommonCancel()}, CancelButton: 1})
			if err != nil || result.Button != 0 {
				abandon()
				if err != nil {
					mygo.RunOnMain(func() {
						if visible() {
							d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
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
			if page := localPageURL(candidate.Path); action == "openBrowser" && page != "" {
				go abandon()
				d.createBrowserAt(page)
				return
			}
			confirm := func(ctx context.Context, id string) error {
				input.FileTabID = id
				err := d.client.Request(ctx, "files.external.confirm", input, nil)
				if err == nil && !allowed && !inApp {
					mygo.RunOnMain(func() {
						if !visible() {
							return
						}
						if d.chat.externalFolders == nil {
							d.chat.externalFolders = map[string][]string{}
						}
						d.chat.externalFolders[worktree] = append(d.chat.externalFolders[worktree], folder)
					})
				}
				return err
			}
			if inApp {
				d.openLinkedFile(worktree, c.TerminalLink{Kind: "file", Path: candidate.Path, Line: target.line, Column: target.column}, sidebar, visible, confirm)
				return
			}
			go func() {
				// Use a short-lived grant so the Runtime rechecks the approved file before launch.
				id := uuid.NewString()
				err := confirm(ctx, id)
				if err == nil {
					grant := c.TerminalRequest{WorktreeID: worktree, FileTabID: id, ExpectedPath: candidate.Path}
					defer func() { _ = d.client.Request(ctx, "terminal.link.close", grant, nil) }()
					if action == "saveAs" {
						err = d.exportHistoryFile(filepath.Base(candidate.Path), func(out *os.File) error {
							for {
								var chunk []byte
								if err := d.client.Request(ctx, "terminal.link.downloadChunk", grant, &chunk); err != nil {
									return err
								}
								if len(chunk) == 0 {
									return nil
								}
								if _, err := out.Write(chunk); err != nil {
									return err
								}
								grant.FileOffset += int64(len(chunk))
							}
						})
						if err != nil {
							mygo.RunOnMain(func() { d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files") })
						}
						return
					}
					var path string
					err = d.client.Request(ctx, "terminal.link.system", grant, &path)
					if err == nil {
						mygo.RunOnMain(func() {
							active = visible()
							if active && action == "openSystem" {
								err = mygo.Shell.OpenPath(path)
							}
						})
						if active && strings.HasPrefix(action, "open:") {
							err = platform.OpenFileWith(ctx, path, strings.TrimPrefix(action, "open:"))
						}
					}
				}
				if err != nil {
					mygo.RunOnMain(func() {
						if visible() {
							d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
						}
					})
				}
			}()
		})
	}()
}
