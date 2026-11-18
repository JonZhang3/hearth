package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) chatComposerStatusDialog(ctx *n.Context, view *chatView) {
	state, t, tr := &view.composerMenu, d.theme, d.tr
	t.DialogContent(ctx, &state.statusDialog, &state.statusOpen, u.DialogOptions{
		Title: tr.ChatComposerStatus(), CloseLabel: tr.ChatComposerClose(),
	}, func(n.Element) {
		thread := view.snapshot.Thread
		row := func(label, value string) {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
				n.Text(ctx, label).Grow(1).TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, value).SingleLine().MaxWidthPercent(60).FontFeatures("tnum").Selectable()
			})
		}
		row(tr.ChatComposerThreadId(), thread.ID)
		var usage struct{ UsedTokens, MaxTokens, TotalProcessedTokens *int64 }
		if json.Unmarshal(thread.Usage, &usage) == nil && usage.UsedTokens != nil {
			value := fmt.Sprint(*usage.UsedTokens)
			if usage.MaxTokens != nil && *usage.MaxTokens > 0 {
				value += fmt.Sprintf(" / %d · %.0f%%", *usage.MaxTokens, 100*float64(*usage.UsedTokens)/float64(*usage.MaxTokens))
			}
			row(tr.ChatComposerContext(), value)
			if usage.MaxTokens != nil && *usage.MaxTokens > 0 {
				width := min(100, max(0, 100*float32(*usage.UsedTokens)/float32(*usage.MaxTokens)))
				n.Box(ctx).FillWidth().Height(6).Radius(999).Clip().Background(t.Tokens.Color("sunken")).Children(func() {
					n.Box(ctx).WidthPercent(width).FillHeight().Radius(999).Background(t.Tokens.Color("primary"))
				})
			}
			if usage.TotalProcessedTokens != nil {
				row(tr.ChatResponseTotalProcessed(), fmt.Sprint(*usage.TotalProcessedTokens))
			}
		}
	})
}

func (d *desktop) chooseComposerAttachments(view *chatView) {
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
	thread := view.snapshot.Thread
	go func() {
		var err error
		if picker {
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ChatComposerUploadAttachment(), Multiple: true})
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
		if len(image) != 0 {
			var item c.ChatAttachment
			err = d.client.Request(job, "chat.attachments.importNative", c.ChatNativeAttachmentImport{
				ThreadID: thread.ID, Name: "clipboard.png", Data: image,
			}, &item)
			if err == nil {
				imported = append(imported, item)
			}
		}
		for i, path := range paths {
			if err != nil || job.Err() != nil {
				break
			}
			var data []byte
			data, err = readComposerAttachment(path)
			if err != nil {
				break
			}
			var item c.ChatAttachment
			err = d.client.Request(job, "chat.attachments.importNative", c.ChatNativeAttachmentImport{
				ThreadID: thread.ID, Name: filepath.Base(path), Data: data,
			}, &item)
			if err == nil {
				imported = append(imported, item)
				progress(i + 1)
			}
		}
		mygo.RunOnMain(func() {
			defer cancel()
			state.importing = false
			state.importCancel = nil
			if d.chat.views[thread.ID] != view || view.snapshot.Thread.WorkspaceID != thread.WorkspaceID {
				return
			}
			if job.Err() != nil {
				d.window.Invalidate()
				return
			}
			mergeComposerAttachments(view, imported)
			if len(imported) != 0 {
				d.flushChat(view)
			}
			if err != nil {
				view.failure = err
			}
			session := d.data.Session
			if active := mainWorkspaceActiveTab(session); active != nil {
				for _, tab := range session.Tabs {
					if chat, ok := tab.(*c.ChatTab); ok && chat.ID == *active && chat.ThreadID == thread.ID {
						view.focusComposer = true
					}
				}
			}
			d.window.Invalidate()
		})
	}()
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

func mergeComposerAttachments(view *chatView, attachments []c.ChatAttachment) {
	if len(attachments) == 0 {
		return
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
			continue
		}
		doc[key], _ = json.Marshal(append(values, item))
	}
	raw, _ := json.Marshal(doc)
	view.draft.Set(view.input, raw)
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
	var doc struct{ Images, Files []c.ChatAttachment }
	_ = json.Unmarshal(raw, &doc)
	return len(doc.Images)+len(doc.Files) > 0
}

func (d *desktop) composerUsesLocalCodex(view *chatView, entry *c.ChatConfigurationProvider) bool {
	thread := view.snapshot.Thread
	return d.data != nil && entry != nil && entry.Kind == "codex" &&
		(len(thread.ProviderAccountID) == 0 || string(thread.ProviderAccountID) == "null") &&
		d.chatWorkspaceIsLocal(thread.WorkspaceID)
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
		for _, row := range state.mcpServers {
			status := tr.ChatComposerMcpStatusDisconnected()
			switch row.Status {
			case "connected":
				status = tr.ChatComposerMcpStatusConnected()
			case "connecting":
				status = tr.ChatComposerMcpStatusConnecting()
			case "error":
				status = tr.ChatComposerMcpStatusError()
			}
			n.Row(ctx).FillWidth().Gap(8).Children(func() {
				n.Text(ctx, row.Name).SingleLine().Grow(1).MinWidth(0)
				n.Text(ctx, status).TextColor(t.Tokens.Color("muted-foreground"))
			})
			if row.Error != "" {
				n.Text(ctx, row.Error).TextColor(t.Tokens.Color("muted-foreground"))
			}
		}
	})
}
