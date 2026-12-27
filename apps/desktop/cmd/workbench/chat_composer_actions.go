package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	native "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type composerUsage struct {
	ModelID               string
	UsedTokens, MaxTokens *int64
}

func formatChatTokens(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	divisor, suffix := 1000., "k"
	if n >= 1000000 {
		divisor, suffix = 1000000, "m"
	}
	scale := 1.
	if n < 10000 || n >= 1000000 {
		scale = 10
	}
	rounded := math.Round(float64(n)/divisor*scale) / scale
	return strconv.FormatFloat(rounded, 'f', -1, 64) + suffix
}

func (d *desktop) chatUsageDetails(ctx *n.Context, usage composerUsage) {
	if usage.UsedTokens == nil {
		return
	}
	t, tr := d.theme, d.tr
	row := func(label, value string) {
		n.Row(ctx).FillWidth().Gap(8).Children(func() {
			n.Text(ctx, label).Grow(1).TextColor(t.Tokens.Color("muted-foreground"))
			n.Text(ctx, value).FontFeatures("tnum")
		})
	}
	value := formatChatTokens(*usage.UsedTokens)
	hasLimit := usage.MaxTokens != nil && *usage.MaxTokens > 0
	var percentage float64
	if hasLimit {
		percentage = float64(*usage.UsedTokens) / float64(*usage.MaxTokens) * 100
		value += fmt.Sprintf(" / %s · %.0f%%", formatChatTokens(*usage.MaxTokens), math.Round(percentage))
	}
	row(tr.ChatResponseContextWindow(), value)
	if hasLimit {
		const trackHeight = 6
		bounded := min(100, max(0, percentage))
		track := "sunken"
		if t.Tokens.Dark {
			track = "muted"
		}
		n.Box(ctx).Role(n.RoleProgress).Label(tr.ChatComposerContext()).Range(0, 100, math.Round(bounded)).
			FillWidth().Height(trackHeight).Radius(trackHeight / 2).Clip().Background(t.Tokens.Color(track)).Children(func() {
			n.Box(ctx).WidthPercent(float32(bounded)).FillHeight().Radius(trackHeight / 2).Background(t.Tokens.Color("context-fill"))
		})
	}
}

func (d *desktop) chatContextMeter(ctx *n.Context, view *chatView, interactive bool) {
	thread := view.snapshot.Thread
	var usage composerUsage
	if json.Unmarshal(thread.Usage, &usage) != nil || usage.UsedTokens == nil || usage.ModelID != "" && (thread.ModelID == nil || *thread.ModelID != usage.ModelID) {
		return
	}
	entry, _ := selectedChatModel(d.chatCatalogEntries(view), chatConfigurationInput(view))
	t, tr := d.theme, d.tr
	label := tr.ChatComposerContext() + ": " + native.FormatNumber(tr.Locale, *usage.UsedTokens, native.NumberOptions{})
	fraction := float32(0)
	if usage.MaxTokens != nil && *usage.MaxTokens > 0 {
		fraction = max(0, min(1, float32(*usage.UsedTokens)/float32(*usage.MaxTokens)))
	}
	state := &view.composerMenu
	trigger := t.Button(ctx, u.ButtonOptions{Label: label, Size: "icon-sm", Variant: u.ButtonGhost, Disabled: !interactive, Expanded: state.usageOpen, Children: func() {
		n.Box(ctx).Size(20, 20).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
			circle := new(n.Path).Circle(r.X+r.W/2, r.Y+r.H/2, 8).Cap(n.RoundCap)
			p.StrokePath(circle, 2, t.Tokens.Color("edge-strong"))
			color := t.Tokens.Color("muted-foreground")
			if fraction > .9 {
				color = t.Tokens.Color("destructive")
			}
			if fraction > 0 {
				p.Transform(n.Rotation(-90), r.X+r.W/2, r.Y+r.H/2, func() { p.StrokePath(circle.Trim(0, fraction), 2, color) })
			}
		})
	}})
	if trigger.Clicked() {
		state.usageOpen = !state.usageOpen
	}
	t.HoverCard(ctx, &state.usagePopup, trigger, &state.usageOpen, u.HoverCardOptions{Width: 320, Radius: u.RadiusXL, Side: u.SheetTop, KeepAnchorFocus: true, OpenDelay: time.Nanosecond, CloseDelay: 150 * time.Millisecond, Label: tr.ChatComposerContext(), Suppressed: !interactive}, func(panel n.Element) {
		panel.Padding(16).AttachTo(trigger, n.AnchorTopEnd, n.AnchorBottomEnd).AttachEdgeMargin(8)
		n.Column(ctx).FillWidth().Gap(12).Children(func() {
			d.chatUsageDetails(ctx, usage)
			if d.composerCanCompact(view, entry) {
				disabled := thread.Status == "running" || thread.ActiveTurnID != nil || thread.MessageCount == 0 || view.configuration.busy || composerSubmitBlocked(view)
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerCompactContext(), Variant: u.ButtonSecondary, Disabled: disabled}).FillWidth().Height(36).Radius(u.RadiusXL).Clicked() {
					state.usageOpen = false
					d.compactComposerChat(view)
				}
			}
		})
	})
}

func (d *desktop) chooseComposerAttachments(view *chatView) {
	// A sheet presented by an inactive app can show selection without enabling Open.
	mygo.App.Focus()
	d.importComposerAttachments(view, nil, nil, true)
}

func (d *desktop) importComposerAttachments(view *chatView, paths []string, image []byte, picker bool) {
	state := &view.composerMenu
	if state.importing {
		return
	}
	if view.plannedCheckout() != nil && !d.chatWorktreeIsLocal(view.worktreeID) {
		// Attaching hands the Chat to its host, where it then stays.
		d.importAfterCheckout(view, paths, image, picker)
		return
	}
	state.importing = true
	run := newAttachmentImport()
	state.imports = run
	view.focusComposer = false
	d.window.Invalidate()
	tr := d.tr
	thread := view.snapshot.Thread
	document := view.draft.Snapshot().Document
	batch := c.ChatAttachmentBatch{ThreadID: thread.ID, BatchID: uuid.NewString()}
	go func() {
		var err error
		if picker {
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: tr.ChatComposerUploadAttachment(), Multiple: true})
		}
		var imported []c.ChatAttachment
		if err == nil {
			imported, err = d.importAttachments(run, batch, document, paths, image)
		}
		mygo.RunOnMain(func() {
			owner := d.chat.views[thread.ID] == view && view.snapshot.Thread.WorktreeID == thread.WorktreeID
			batch.Commit = owner && err == nil && len(imported) > 0
			go func() {
				finishErr := d.client.Request(context.Background(), "chat.attachments.finishBatch", batch, nil)
				mygo.RunOnMain(func() {
					if d.finishComposerImport(view, thread, batch.Commit, imported, errors.Join(err, finishErr)) {
						// A capture added to the Chat has served its purpose in the tray.
						d.closeCaptures(paths)
					}
				})
			}()
		})
	}()
}

// importAfterCheckout attaches files once the branch or the Worktree the Chat
// asked for is ready. Nothing is checked out before files were picked.
func (d *desktop) importAfterCheckout(view *chatView, paths []string, image []byte, picker bool) {
	enter := func(paths []string) {
		d.startCheckout(view, d.tr.ChatComposerUploadAttachment(), func() { d.importComposerAttachments(view, paths, image, false) })
	}
	if !picker {
		enter(paths)
		return
	}
	title := d.tr.ChatComposerUploadAttachment()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: title, Multiple: true})
		mygo.RunOnMain(func() {
			if err != nil {
				d.showChatError(d.tr.ErrorTitlesAddAttachment(), err)
			} else if len(paths) > 0 {
				enter(paths)
			}
		})
	}()
}

// finishComposerImport reports whether the files joined the Composer.
func (d *desktop) finishComposerImport(view *chatView, thread c.ChatThread, commit bool, imported []c.ChatAttachment, err error) bool {
	view.composerMenu.importing = false
	view.composerMenu.imports.stop()
	view.composerMenu.imports = nil
	if d.chat.views[thread.ID] != view || view.snapshot.Thread.WorktreeID != thread.WorktreeID {
		return false
	}
	defer d.window.Invalidate()
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			d.showChatError(d.tr.ErrorTitlesAddAttachment(), err)
		}
		return false
	}
	if commit {
		if !mergeComposerAttachments(view, imported) {
			d.toasts.Show(u.ToastWarning, d.tr.ChatComposerImageLimit(), u.ToastOptions{})
			return false
		}
		d.flushChat(view)
	}
	if d.data == nil {
		return commit
	}
	session := d.data.Session
	if active := mainViewActiveTab(session); active != nil {
		for _, tab := range session.Tabs {
			if chat, ok := tab.(*c.ChatTab); ok && chat.ID == *active && chat.ThreadID == thread.ID {
				view.focusComposer = true
				break
			}
		}
	}
	return commit
}

// composerAttachment describes the file at path and how to attach it. The Chat
// refers to the file itself, but copies one in a temporary folder of the system,
// such as a dragged screenshot, which would soon be gone.
func composerAttachment(path string) (input c.ChatLocalAttachmentImport, header []byte, size int64, err error) {
	if path, err = filepath.Abs(path); err != nil {
		return input, nil, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return input, nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return input, nil, 0, errors.New("invalid Chat attachment")
	}
	file, err := os.Open(path)
	if err != nil {
		return input, nil, 0, err
	}
	defer func() { _ = file.Close() }()
	input = c.ChatLocalAttachmentImport{Name: filepath.Base(path), Path: path, Copy: temporaryFile(path)}
	header, err = io.ReadAll(io.LimitReader(file, 512))
	return input, header, info.Size(), err
}

func temporaryFile(path string) bool {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	folders := []string{os.TempDir()}
	if runtime.GOOS != "windows" {
		// macOS gives each person a folder of their own besides these.
		folders = append(folders, "/tmp", "/var/tmp")
	}
	return slices.ContainsFunc(folders, func(folder string) bool {
		folder, err := filepath.EvalSymlinks(folder)
		if err != nil {
			return false
		}
		relative, err := filepath.Rel(folder, path)
		return err == nil && filepath.IsLocal(relative)
	})
}

func mergeComposerAttachments(view *chatView, attachments []c.ChatAttachment) bool {
	if len(attachments) == 0 {
		return true
	}
	doc := composerAttachmentDocument(view.draft.Snapshot().Document)
	for _, item := range attachments {
		key := "files"
		if c.ChatImageAttachment(item.MimeType) {
			key = "images"
		}
		var values []c.ChatAttachment
		_ = json.Unmarshal(doc[key], &values)
		if key == "images" && len(values) >= c.ChatDraftImageLimit {
			return false
		}
		doc[key], _ = json.Marshal(append(values, item))
	}
	raw, _ := json.Marshal(doc)
	view.draft.Set(view.input, raw)
	return true
}

func composerAttachmentDocument(raw json.RawMessage) map[string]json.RawMessage {
	doc := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &doc)
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	doc["version"] = json.RawMessage("1")
	for _, key := range []string{"contexts", "images"} {
		if doc[key] == nil {
			doc[key] = json.RawMessage("[]")
		}
	}
	return doc
}

func hasComposerAttachments(raw json.RawMessage) bool {
	var doc struct {
		Images, Files []c.ChatAttachment
		PastedTexts   []composerPaste
	}
	_ = json.Unmarshal(raw, &doc)
	return len(doc.Images)+len(doc.Files) > 0 || slices.ContainsFunc(doc.PastedTexts, func(p composerPaste) bool { return strings.TrimSpace(p.Text) != "" })
}

func (d *desktop) composerCanShowMCP(view *chatView, entry *c.ChatConfigurationProvider) bool {
	thread := view.snapshot.Thread
	return d.data != nil && entry != nil && (entry.Kind == "codex" || entry.Kind == "opencode" || entry.Kind == "claude") &&
		d.chatWorktreeIsLocal(thread.WorktreeID)
}

func (d *desktop) composerCanCompact(view *chatView, entry *c.ChatConfigurationProvider) bool {
	if entry == nil || d.data == nil || !d.chatWorktreeIsLocal(view.snapshot.Thread.WorktreeID) {
		return false
	}
	switch entry.Kind {
	case "codex", "claude", "opencode", "pi":
		return true
	}
	return false
}

func composerCompacting(view *chatView) bool {
	for _, activity := range view.snapshot.Activities {
		if activity.Kind == "compaction" && activity.Status == "running" {
			return true
		}
	}
	return false
}

func (d *desktop) compactComposerChat(view *chatView) {
	id := view.snapshot.Thread.ID
	go func() {
		var snapshot c.ChatThreadSnapshot
		err := d.client.Request(context.Background(), "chat.thread.compact", map[string]string{"threadId": id}, &snapshot)
		mygo.RunOnMain(func() {
			if err == nil {
				d.acceptChat(view, &snapshot)
			} else {
				d.showChatError(d.tr.ErrorTitlesCompactChat(), err)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) openComposerMCP(view *chatView) {
	state := &view.composerMenu
	if state.mcpLoading {
		return
	}
	state.mcpOpen, state.mcpLoading = true, true
	state.mcpError, state.mcpServers = nil, nil
	id := view.snapshot.Thread.ID
	go func() {
		var rows []c.ChatComposerMCPServer
		err := d.client.Request(context.Background(), "chat.mcp.status", map[string]string{"threadId": id}, &rows)
		mygo.RunOnMain(func() {
			state.mcpServers, state.mcpError, state.mcpLoading = rows, err, false
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) chatComposerMCPDialog(ctx *n.Context, view *chatView) {
	state, t, tr := &view.composerMenu, d.theme, d.tr
	t.DialogContent(ctx, &state.mcpDialog, &state.mcpOpen, u.DialogOptions{
		Title: tr.ChatComposerMcp(), CloseLabel: tr.ChatComposerClose(), Scrollable: true,
	}, func(n.Element) {
		t.DialogTitle(ctx, tr.ChatComposerMcp())
		switch {
		case state.mcpLoading:
			t.Spinner(ctx, tr.ChatComposerMcpStatusConnecting())
		case state.mcpError != nil:
			d.errorNotice(ctx, state.mcpError, "userErrors.chat")
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerRetrySearch(), Variant: u.ButtonSecondary}).Clicked() {
				d.openComposerMCP(view)
			}
		case len(state.mcpServers) == 0:
			n.Text(ctx, tr.ChatComposerMcpEmpty()).TextColor(t.Tokens.Color("muted-foreground"))
		}
		n.Column(ctx).FillWidth().Gap(6).Children(func() {
			for _, row := range state.mcpServers {
				status := tr.ChatComposerMcpStatusDisconnected()
				color := t.Tokens.Color("muted-foreground")
				switch row.Status {
				case "unknown":
					status = tr.ChatComposerMcpStatusUnknown()
				case "connected":
					status = tr.ChatComposerMcpStatusConnected()
					color = t.Tokens.Color("success")
				case "connecting":
					status = tr.ChatComposerMcpStatusConnecting()
				case "error":
					status = tr.ChatComposerMcpStatusError()
					color = t.Tokens.Color("destructive")
				}
				n.Row(ctx).FillWidth().Gap(12).Padding(6, 10).Radius(u.RadiusSM).Border(1, t.Tokens.Color("edge")).Children(func() {
					n.Text(ctx, chatServerLabel(row.Name)).SingleLine().Grow(1).MinWidth(0)
					n.Text(ctx, status).Shrink(0).TextColor(color)
				})
				if row.Error != "" {
					n.Text(ctx, row.Error).TextColor(t.Tokens.Color("muted-foreground"))
				}
			}
		})
	})
}
