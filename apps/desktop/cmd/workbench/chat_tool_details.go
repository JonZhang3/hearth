package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"path/filepath"
	"time"
)

func toolText(values ...any) string {
	for _, value := range values {
		if s, ok := value.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

type chatToolPatchState struct {
	raw   string
	valid bool
	diff  editor.DiffState
}

type chatToolChange struct{ path, patch, previous string }

func chatToolWebSearch(a c.ChatActivity) map[string]any {
	if web, ok := a.Payload["webSearch"].(map[string]any); ok {
		return web
	}
	item := chatToolPayload(a)
	if item["type"] == "webSearch" {
		web, _ := item["action"].(map[string]any)
		return web
	}
	return nil
}

func chatToolChanges(a c.ChatActivity) []chatToolChange {
	if a.Tool != nil && len(a.Tool.Changes) > 0 {
		changes := make([]chatToolChange, len(a.Tool.Changes))
		for i, v := range a.Tool.Changes {
			changes[i] = chatToolChange{path: v.Path, patch: v.Diff, previous: v.PreviousPath}
		}
		return changes
	}
	item := chatToolPayload(a)
	changes := []chatToolChange{}
	values, _ := item["changes"].([]any)
	for _, v := range values {
		record, _ := v.(map[string]any)
		if path := toolText(record["path"]); path != "" {
			changes = append(changes, chatToolChange{path: path, patch: toolText(record["diff"])})
		}
	}
	if len(changes) == 0 && a.Payload["itemType"] == "file-change" {
		files, _ := a.Payload["changedFiles"].([]any)
		for _, v := range files {
			if path := toolText(v); path != "" {
				changes = append(changes, chatToolChange{path: path})
			}
		}
		if len(changes) == 1 {
			changes[0].patch = toolText(a.Payload["detail"], a.Detail)
		}
	}
	return changes
}

// Provider output is shown literally. Never interpret a tool result as assistant Markdown.
func (d *desktop) chatNonCommandDetails(ctx *n.Context, view *chatView, a c.ChatActivity, changes []chatToolChange, output string) {
	d.chatNestedToolResults(ctx, a)
	for i, change := range changes {
		key := ctx.Key(i)
		if change.previous != "" {
			n.Text(key, change.previous+" →").FillWidth().Wrap().Selectable().TextColor(d.theme.Tokens.Color("muted-foreground"))
		}
		d.chatPathChip(key, view.snapshot.Thread.WorktreeID, change.path, "")
		if change.patch == "" {
			continue
		}
		box := n.Column(key).FillWidth().MinWidth(0)
		state := n.Local(box, "patch", func() chatToolPatchState { return chatToolPatchState{} })
		if state.raw != change.patch {
			state.raw, state.valid = change.patch, false
			patch := change.patch
			if strings.HasPrefix(patch, "@@") {
				patch = "--- a/file\n+++ b/file\n" + patch
			}
			if parsed, err := editor.ParsePatch(patch); err == nil && len(parsed) == 1 {
				state.diff.SetPatch(parsed[0])
				state.valid = true
			}
		}
		box.Children(func() {
			if !state.valid {
				d.chatToolCodeSection(key, d.tr.ToolDetailsOutput(), change.patch, "", change.patch)
				return
			}
			st := &state.diff
			st.Layout, st.FitContent, st.Wrap, st.LineSelection = editor.DiffUnified, true, true, true
			st.Font, st.Theme = n.Font{Family: d.theme.CodeFont, Size: d.theme.CodeFontSize}, d.fileEditorTheme()
			added, deleted := st.Stats()
			n.Row(key).Gap(4).Children(func() { d.sourceDiffStatsText(key, c.SourceControlLineStats{Additions: added, Deletions: deleted}) })
			n.Scroll(key).FillWidth().MaxHeight(384).Children(func() { editor.DiffView(key, st).FillWidth().MinWidth(0).Label(change.patch) })
		})
	}
	if len(changes) > 0 {
		if a.Tool != nil && len(a.Tool.Results) > 0 {
			d.chatToolResultBlocks(ctx, view, a)
		}
		if output != "" {
			d.chatToolCodeSection(ctx, d.tr.ToolDetailsOutput(), output, "", output)
		}
		return
	}
	p, item := a.Payload, chatToolPayload(a)
	section := func(label string, value any, copyable bool) {
		if value == nil {
			return
		}
		box := n.Column(ctx.Key(label)).FillWidth().MinWidth(0)
		state := n.Local(box, "formatted-json", func() toolJSONSection { return toolJSONSection{} })
		box.OnUnmount(func() {
			state.mounted, state.initialized = false, false
			state.pending = nil
		})
		state.mounted = true
		if !state.initialized || state.revision != a.UpdatedAt || state.activity != a.ID {
			if state.activity != a.ID {
				state.text = ""
			}
			state.initialized, state.activity, state.revision = true, a.ID, a.UpdatedAt
			state.pending = value
			state.generation++
			d.prepareToolJSON(state)
		}
		if state.text != "" {
			copyText := ""
			if copyable {
				copyText = state.text
			}
			box.Children(func() { d.chatToolCodeSection(ctx.Key(label), label, state.text, "", copyText) })
		}
	}
	input := p["input"]
	if input == nil {
		input = item["arguments"]
		if input == nil {
			input = item["input"]
		}
	}
	section(d.tr.ToolDetailsInput(), input, false)
	if p["detailTruncated"] == true {
		n.Text(ctx, d.tr.ChatResponseTruncated()).FontSize(d.theme.UIFontSize)
	}
	if delta := toolText(p["outputDelta"]); delta != "" && delta != output {
		output = strings.Join(nonemptyToolParts(output, delta), "\n")
	}
	if failure, ok := item["error"].(map[string]any); ok && output == "" {
		output = toolText(failure["message"])
	}
	if output == "" {
		output = toolText(item["output"], item["error"])
	}
	if output != "" {
		d.chatToolCodeSection(ctx.Key("output"), d.tr.ToolDetailsOutput(), output, "", output)
	}
	if a.Tool != nil && len(a.Tool.Results) > 0 {
		d.chatToolResultBlocks(ctx, view, a)
		return
	}
	result, _ := p["result"].(map[string]any)
	structured := result["structured"]
	if structured == nil {
		if raw, ok := item["result"].(map[string]any); ok {
			structured = raw["structuredContent"]
			if structured == nil {
				structured = raw["content"]
			}
		}
	}
	section(d.tr.ToolDetailsResult(), structured, true)
	// Older adapters persisted their native item directly, without normalized sections.
	web := chatToolWebSearch(a)
	worktree := view.snapshot.Thread.WorktreeID
	if web != nil {
		render := func(title string, value any) {
			if text := toolText(value); text != "" {
				n.Text(ctx, title).FontSize(d.theme.UIFontSize).TextColor(d.theme.Tokens.Color("muted-foreground"))
				if !d.chatWebsiteLink(ctx, worktree, text, text, false, false) {
					n.Text(ctx, text).FontSize(d.theme.UIFontSize).Selectable()
				}
			}
		}
		queries, _ := web["queries"].([]any)
		for _, q := range queries {
			render(d.tr.ToolDetailsQuery(), q)
		}
		if len(queries) == 0 {
			render(d.tr.ToolDetailsQuery(), web["query"])
		}
		render(d.tr.ToolDetailsUrl(), web["url"])
		render(d.tr.ToolDetailsPattern(), web["pattern"])
		results, _ := web["results"].([]any)
		for _, value := range results {
			hit, _ := value.(map[string]any)
			href := toolText(hit["url"])
			label := toolText(hit["title"], href)
			if !d.chatWebsiteLink(ctx, worktree, href, label, false, false) {
				n.Text(ctx, label).FontSize(d.theme.UIFontSize).Selectable()
			}
			if snippet := toolText(hit["snippet"]); snippet != "" {
				n.Text(ctx, snippet).FontSize(d.theme.UIFontSize).Selectable()
			}
		}
	}
	links, _ := result["links"].([]any)
	for _, value := range links {
		link, _ := value.(map[string]any)
		href := toolText(link["url"])
		label := toolText(link["label"], href)
		if !d.chatWebsiteLink(ctx, worktree, href, label, false, false) {
			n.Text(ctx, label).FontSize(d.theme.UIFontSize).Selectable()
		}
	}
	images, _ := result["images"].([]any)
	targetPreview := (p["itemType"] == "file-read" || p["itemType"] == "image-view") && toolText(p["target"]) != ""
	if !targetPreview {
		for i, value := range images[:min(len(images), 8)] {
			img, _ := value.(map[string]any)
			d.chatToolImage(ctx.Key(i), view, toolText(img["data"]))
		}
	}
	if input == nil && output == "" && structured == nil && web == nil && result == nil && len(item) > 0 {
		section(d.tr.ToolDetailsResult(), item, true)
	}
}

// Each mounted section owns at most one formatting job plus its latest pending revision.
type toolJSONSection struct {
	activity, revision, text   string
	generation                 uint64
	initialized, mounted, busy bool
	pending                    any
}

func (d *desktop) prepareToolJSON(state *toolJSONSection) {
	if state.busy || !state.mounted || state.pending == nil {
		return
	}
	value, generation := state.pending, state.generation
	state.pending, state.busy = nil, true
	go func() {
		raw, err := json.MarshalIndent(value, "", "  ")
		var text string
		if err == nil {
			const limit = 128 << 10
			if len(raw) > limit {
				end := limit
				for !utf8.RuneStart(raw[end]) {
					end--
				}
				text = string(raw[:end]) + "…"
			} else {
				text = string(raw)
			}
		}
		mygo.RunOnMain(func() {
			state.busy = false
			if !state.mounted {
				return
			}
			if generation != state.generation {
				d.prepareToolJSON(state)
				return
			}
			if state.text != text {
				state.text = text
				if d.window != nil {
					d.window.Invalidate()
				}
			}
		})
	}()
}

// Embedded tool images have no attachment file. Decode away from the UI thread and
// ignore an older decode when a streaming tool replaces the image at the same index.
// Prefer the image the agent actually saw. A current worktree file is a
// fallback when the provider has no recorded image bytes.
func (d *desktop) chatViewedImageThumbnail(ctx *n.Context, view *chatView, activityID, path string, activate bool) {
	worktree := view.worktreeID
	input := c.ChatToolImageRead{WorktreeID: worktree, ThreadID: view.snapshot.Thread.ID, ActivityID: activityID}
	target, ok := resolveChatPath(path, d.chatWorktreePath(worktree), false)
	load := func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var data []byte
		err := d.client.Request(ctx, "chat.history.readToolImage", input, &data)
		if err == nil && len(data) > 0 {
			return data, nil
		}
		if ok && target.inside {
			return d.readMarkdownWorktreeImage(ctx, worktree, target.relative)
		}
		return nil, errors.New("recorded tool image is unavailable")
	}
	d.chatImagePreviewCard(ctx, view, c.ChatAttachment{Name: filepath.Base(path)}, false, load, nil, chatImageCardOptions{toolThumbnail: true, activate: activate})
}

func (d *desktop) chatToolResourceImage(ctx *n.Context, view *chatView, source string) {
	if view.markdownMedia == nil {
		view.markdownMedia = &chatMarkdownMedia{}
	}
	box := n.Column(ctx).FillWidth()
	state := n.Local(box, "tool-media", func() chatMarkdownState { return chatMarkdownState{} })
	state.media = view.markdownMedia
	state.worktree = view.worktreeID
	state.worktreePath = d.chatWorktreePath(view.worktreeID)
	state.width = box.LayoutBounds().W
	if target, ok := resolveChatPath(source, state.worktreePath, false); ok && target.inside {
		source = (&url.URL{Path: target.relative}).String()
	}
	state.mediaFrame++
	box.OnUnmount(func() { state.media.dropInterest(state, true) })
	box.Children(func() { d.chatMarkdownImageURL(ctx, state, source, d.tr.ChatResponseImageUnavailable(), true) })
	state.media.dropInterest(state, false)
}

func (d *desktop) chatToolResultBlocks(ctx *n.Context, view *chatView, a c.ChatActivity) {
	for i, block := range a.Tool.Results {
		key := ctx.Key(i)
		switch block.Kind {
		case "code", "terminal", "diff", "json":
			d.chatToolCodeSection(key, d.tr.ToolDetailsResult(), block.Text, "", block.Text)
		case "agent":
			// An imported child can lack a local detail record.
			if idx := slices.IndexFunc(view.snapshot.Agents, func(agent c.ChatAgent) bool { return agent.ID == block.URI }); idx >= 0 {
				agent := view.snapshot.Agents[idx]
				if d.theme.Button(key, u.ButtonOptions{Label: agent.Title, Variant: u.ButtonLink}).Clicked() {
					d.openChatAgent(view.worktreeID, agent)
				}
			} else {
				n.Text(key, toolText(block.Text, block.URI)).Selectable()
			}
		case "file", "image-file":
			if block.File != nil {
				d.historyFileCard(key, c.HistoryFileRequest{WorktreeID: view.worktreeID, ThreadID: a.ThreadID, ActivityID: a.ID, ResultIndex: i, HistoryFileRef: c.HistoryFileRef{Name: block.File.Name}})
				continue
			}
			d.chatPathChip(key, view.worktreeID, block.URI, "")
			if block.Kind == "image-file" {
				d.chatToolResourceImage(key, view, block.URI)
			}
		case "image":
			if block.Image != nil {
				item, thread, worktree := *block.Image, a.ThreadID, view.worktreeID
				d.chatImagePreviewCard(key, view, item, false, func() ([]byte, error) { return d.readChatAttachmentImage(worktree, thread, item) }, nil, chatImageCardOptions{hideTooltip: true})
				continue
			}
			if strings.HasPrefix(block.URI, "https://") || strings.HasPrefix(block.URI, "http://") {
				d.chatToolResourceImage(key, view, block.URI)
			} else {
				data := block.URI
				if strings.HasPrefix(data, "data:") {
					_, data, _ = strings.Cut(data, ",")
				}
				d.chatToolImage(key, view, data)
			}
		case "link":
			label := block.Text
			if label == "" {
				label = block.URI
			}
			if !d.chatWebsiteLink(key, view.worktreeID, block.URI, label, false, false) {
				n.Text(key, label).Selectable()
			}
		default:
			n.Text(key, block.Text).Wrap().Selectable().FontSize(d.theme.UIFontSize)
		}
	}
}

func (d *desktop) chatToolImage(ctx *n.Context, view *chatView, data string) {
	box := n.Column(ctx).FillWidth()
	type imageState struct {
		source   string
		bitmap   n.ImageSource
		expanded bool
	}
	state := n.Local(box, "image", func() imageState { return imageState{} })
	if state.source != data {
		*state = imageState{source: data}
		if len(data) <= 14<<20 {
			go func() {
				raw, err := base64.StdEncoding.DecodeString(data)
				if err != nil {
					return
				}
				bitmap, err := decodeChatMarkdownImage(raw, 1024)
				if err != nil {
					return
				}
				mygo.RunOnMain(func() {
					if state.source == data && d.window != nil {
						state.bitmap = bitmap
						d.window.Invalidate()
					}
				})
			}()
		}
	}
	box.Children(func() {
		if state.bitmap == nil {
			n.Text(ctx, d.tr.ChatResponseImageUnavailable()).FontSize(d.theme.UIFontSize)
			return
		}
		w, h := n.ImageSize(state.bitmap)
		limit := float32(128)
		if state.expanded {
			limit = 384
		}
		ratio := min(1, limit/max(1, h), 1.5*limit/max(1, w))
		button := d.theme.ButtonBase(ctx, false).Role(n.RoleButton).Label(d.tr.ChatResponsePreviewImage()).Expanded(state.expanded).Size(w*ratio, h*ratio)
		button.Children(func() { n.Image(ctx, state.bitmap).Fill().Fit(n.ScaleDown) })
		if button.Clicked() {
			view.holdChatTitle(button)
			state.expanded = !state.expanded
			ctx.Invalidate()
		}
	})
}

func (d *desktop) chatNestedToolResults(ctx *n.Context, a c.ChatActivity) {
	nested, _ := a.Payload["nestedTools"].(map[string]any)
	for _, id := range slices.Sorted(maps.Keys(nested)) {
		row, _ := nested[id].(map[string]any)
		label := toolText(row["name"])
		if status := toolText(row["status"]); status == "failed" {
			label += " · " + d.tr.ChatResponseFailed()
		}
		if body := toolText(row["output"]); body != "" {
			d.chatToolCodeSection(ctx.Key(id), label, body, "", body)
		} else {
			n.Text(ctx.Key(id), label).Wrap()
		}
	}
}
