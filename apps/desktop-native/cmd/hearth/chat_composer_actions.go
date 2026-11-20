package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func (d *desktop) chatComposerStatusDialog(ctx *n.Context, view *chatView) {
	state, t, tr := &view.composerMenu, d.theme, d.tr
	t.DialogContent(ctx, &state.statusDialog, &state.statusOpen, u.DialogOptions{
		Title: tr.ChatComposerStatus(), CloseLabel: tr.ChatComposerClose(),
	}, func(n.Element) {
		t.DialogTitle(ctx, tr.ChatComposerStatus())
		n.Row(ctx).FillWidth().Gap(12).Children(func() {
			n.Text(ctx, tr.ChatComposerThreadId()).Grow(1).TextColor(t.Tokens.Color("muted-foreground"))
			n.Text(ctx, view.snapshot.Thread.ID).SingleLine().MaxWidthPercent(60).Font(t.UIMonospaceFont).FontSize(t.UIFontSize - 2).Selectable()
		})
		var usage composerUsage
		if json.Unmarshal(view.snapshot.Thread.Usage, &usage) == nil {
			d.chatUsageDetails(ctx, usage)
		}
	})
}

type composerUsage struct {
	ModelID                                     string
	UsedTokens, MaxTokens, TotalProcessedTokens *int64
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
	if usage.MaxTokens != nil && *usage.MaxTokens > 0 {
		value += fmt.Sprintf(" / %s · %.0f%%", formatChatTokens(*usage.MaxTokens), 100*float64(*usage.UsedTokens)/float64(*usage.MaxTokens))
	}
	row(tr.ChatResponseContextWindow(), value)
	if usage.MaxTokens != nil && *usage.MaxTokens > 0 {
		width := min(100, max(0, 100*float32(*usage.UsedTokens)/float32(*usage.MaxTokens)))
		n.Box(ctx).FillWidth().Height(6).Radius(999).Clip().Background(t.Tokens.Color("sunken")).Children(func() {
			n.Box(ctx).WidthPercent(width).FillHeight().Radius(999).Background(t.Tokens.Color("context-fill"))
		})
	}
	if usage.TotalProcessedTokens != nil {
		row(tr.ChatResponseTotalProcessed(), formatChatTokens(*usage.TotalProcessedTokens))
	}
}

func (d *desktop) chatContextMeter(ctx *n.Context, view *chatView, interactive bool) {
	thread := view.snapshot.Thread
	var usage composerUsage
	if json.Unmarshal(thread.Usage, &usage) != nil || usage.UsedTokens == nil || usage.ModelID != "" && (thread.ModelID == nil || *thread.ModelID != usage.ModelID) {
		return
	}
	entry, model := selectedChatModel(d.chatCatalogEntries(view), chatConfigurationInput(view))
	if usage.MaxTokens == nil && model != nil && model.ContextWindowTokens != nil && *model.ContextWindowTokens > 0 {
		maxTokens := int64(*model.ContextWindowTokens)
		usage.MaxTokens = &maxTokens
	}
	t, tr := d.theme, d.tr
	label := fmt.Sprintf("%s: %d", tr.ChatComposerContext(), *usage.UsedTokens)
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
	t.HoverCard(ctx, &state.usagePopup, trigger, &state.usageOpen, u.HoverCardOptions{Width: 320, Radius: 16, Side: u.SheetTop, KeepAnchorFocus: true, OpenDelay: time.Nanosecond, CloseDelay: 150 * time.Millisecond, Label: tr.ChatComposerContext(), Suppressed: !interactive}, func(panel n.Element) {
		panel.Padding(16).AttachTo(trigger, n.AnchorTopEnd, n.AnchorBottomEnd).AttachEdgeMargin(8)
		n.Column(ctx).FillWidth().Gap(12).Children(func() {
			d.chatUsageDetails(ctx, usage)
			if d.composerCanCompact(view, entry) {
				disabled := thread.Status == "running" || thread.ActiveTurnID != nil || thread.MessageCount == 0 || view.configuration.busy || composerSubmitBlocked(view)
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerCompactContext(), Variant: u.ButtonSecondary, Disabled: disabled}).FillWidth().Height(36).Radius(12).Clicked() {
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
	state.importing = true
	job, cancel := context.WithCancel(context.Background())
	state.importCancel = cancel
	state.importCompleted, state.importTotal = 0, 0
	view.focusComposer = false
	tr := d.tr
	thread := view.snapshot.Thread
	var current struct{ Images, Files []c.ChatAttachment }
	_ = json.Unmarshal(view.draft.Snapshot().Document, &current)
	batch := c.ChatAttachmentBatch{ThreadID: thread.ID, BatchID: uuid.NewString()}
	go func() {
		var err error
		if picker {
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: tr.ChatComposerUploadAttachment(), Multiple: true})
		}
		total := len(paths)
		if len(image) != 0 {
			total++
		}
		progress := func(done int) {
			mygo.RunOnMain(func() {
				if state.importing && job.Err() == nil {
					state.importCompleted, state.importTotal = done, total
					d.window.Invalidate()
				}
			})
		}
		progress(0)
		var imported []c.ChatAttachment
		imageCount, fileCount := len(current.Images), len(current.Files)
		add := func(name string, data []byte) error {
			if err := job.Err(); err != nil {
				return err
			}
			if c.ChatImageAttachment(http.DetectContentType(data)) {
				imageCount++
				if imageCount > c.ChatDraftImageLimit || len(data) > c.ChatImageAttachmentLimit {
					return errors.New(tr.ChatComposerImageLimit())
				}
			} else {
				fileCount++
				if fileCount > 100 {
					return errors.New(tr.ChatComposerFileLimit())
				}
			}
			var item c.ChatAttachment
			// Await the staged write before cancelling so cleanup cannot race a late write.
			if err := d.client.Request(context.Background(), "chat.attachments.importNative", c.ChatNativeAttachmentImport{ThreadID: thread.ID, BatchID: batch.BatchID, Name: name, Data: data}, &item); err != nil {
				return err
			}
			imported = append(imported, item)
			progress(len(imported))
			return nil
		}
		if len(image) != 0 {
			err = add("clipboard.png", image)
		}
		for _, path := range paths {
			if err != nil || job.Err() != nil {
				break
			}
			data, readErr := readComposerAttachment(path)
			if readErr != nil {
				err = readErr
				break
			}
			err = add(filepath.Base(path), data)
		}

		mygo.RunOnMain(func() {
			owner := d.chat.views[thread.ID] == view && view.snapshot.Thread.WorkspaceID == thread.WorkspaceID
			batch.Commit = owner && err == nil && job.Err() == nil && len(imported) > 0
			if job.Err() != nil {
				err = nil
			}
			cancel()
			state.importCancel = nil
			go func() {
				finishErr := d.client.Request(context.Background(), "chat.attachments.finishBatch", batch, nil)
				mygo.RunOnMain(func() { d.finishComposerImport(view, thread, batch.Commit, imported, errors.Join(err, finishErr)) })
			}()
		})
	}()
}

func (d *desktop) finishComposerImport(view *chatView, thread c.ChatThread, commit bool, imported []c.ChatAttachment, err error) {
	view.composerMenu.importing = false
	if d.chat.views[thread.ID] != view || view.snapshot.Thread.WorkspaceID != thread.WorkspaceID {
		return
	}
	defer d.window.Invalidate()
	if err != nil {
		view.failure = err
		return
	}
	if commit {
		if !mergeComposerAttachments(view, imported) {
			view.failure = errors.New(d.tr.ChatComposerImageLimit())
			return
		}
		d.flushChat(view)
	}
	if d.data == nil {
		return
	}
	session := d.data.Session
	if active := mainWorkspaceActiveTab(session); active != nil {
		for _, tab := range session.Tabs {
			if chat, ok := tab.(*c.ChatTab); ok && chat.ID == *active && chat.ThreadID == thread.ID {
				view.focusComposer = true
				break
			}
		}
	}
}

func readComposerAttachment(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > c.ChatFileAttachmentLimit {
		return nil, fmt.Errorf("invalid Chat attachment")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, c.ChatFileAttachmentLimit+1))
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
		d.chatWorkspaceIsLocal(thread.WorkspaceID)
}

func (d *desktop) composerCanCompact(view *chatView, entry *c.ChatConfigurationProvider) bool {
	if entry == nil || d.data == nil || !d.chatWorkspaceIsLocal(view.snapshot.Thread.WorkspaceID) {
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
				view.failure = err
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
			t.FieldError(ctx, tr.UserError(state.mcpError, "userErrors.chat"))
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
				n.Row(ctx).FillWidth().Gap(12).Padding(6, 10).Radius(6).Border(1, t.Tokens.Color("edge")).Children(func() {
					n.Text(ctx, row.Name).SingleLine().Grow(1).MinWidth(0)
					n.Text(ctx, status).Shrink(0).TextColor(color)
				})
				if row.Error != "" {
					n.Text(ctx, row.Error).TextColor(t.Tokens.Color("muted-foreground"))
				}
			}
		})
	})
}
