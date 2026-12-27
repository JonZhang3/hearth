package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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
	large bool
	stats c.SourceControlLineStats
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
			state.raw, state.valid, state.large = change.patch, false, len(change.patch) > diffEditBytes
			if state.large {
				size := patchChangeSize(change.patch)
				state.stats, state.diff = c.SourceControlLineStats{Additions: size.added, Deletions: size.deleted}, editor.DiffState{}
			}
			patch := change.patch
			if strings.HasPrefix(patch, "@@") {
				patch = "--- a/file\n+++ b/file\n" + patch
			}
			if state.large {
				// Only its line counts are shown.
			} else if parsed, err := editor.ParsePatch(patch); err == nil && len(parsed) == 1 {
				state.diff.SetPatch(parsed[0])
				state.valid = true
			}
		}
		box.Children(func() {
			if state.large {
				if state.stats != (c.SourceControlLineStats{}) {
					n.Row(key).Gap(4).Children(func() { d.sourceDiffStatsText(key, state.stats) })
				}
				n.Text(key, d.tr.SourceControlDiffTooLargeDescription()).TextColor(d.theme.Tokens.Color("muted-foreground"))
				return
			}
			if !state.valid {
				d.chatToolCodeSection(key, d.tr.ToolDetailsOutput(), change.patch, "", change.patch, "")
				return
			}
			st := &state.diff
			st.Layout, st.FitContent, st.Wrap, st.LineSelection = editor.DiffUnified, true, true, true
			st.Font, st.Theme = n.Font{Family: d.theme.CodeFont, Size: d.theme.CodeFontSize}, d.readOnlyEditorTheme()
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
			d.chatToolVerbatimOutput(ctx, a, d.tr.ToolDetailsOutput(), output, "", "")
		}
		return
	}
	p, item := a.Payload, chatToolPayload(a)
	input := p["input"]
	if input == nil {
		input = item["arguments"]
		if input == nil {
			input = item["input"]
		}
	}
	if hasChatToolInput(input) {
		d.chatToolJSONSection(ctx, a, d.tr.ToolDetailsInput(), input, toolJSONValue, false)
	}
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
		d.chatToolJSONSection(ctx.Key("output"), a, d.tr.ToolDetailsOutput(), output, toolJSONCode, true)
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
	d.chatToolJSONSection(ctx, a, d.tr.ToolDetailsResult(), structured, toolJSONValue, true)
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
	// A tool still running has no result yet; its raw item is not one.
	if a.Status != "running" && input == nil && output == "" && structured == nil && web == nil && result == nil && len(item) > 0 {
		d.chatToolJSONSection(ctx, a, d.tr.ToolDetailsResult(), item, toolJSONValue, true)
	}
}

func hasChatToolInput(value any) bool {
	switch input := value.(type) {
	case nil:
		return false
	case map[string]any:
		return len(input) > 0
	case []any:
		return len(input) > 0
	case string:
		input = strings.TrimSpace(input)
		if input == "" || input == "null" {
			return false
		}
		if len(input) >= 2 && (input[0] == '{' && input[len(input)-1] == '}' || input[0] == '[' && input[len(input)-1] == ']') {
			return strings.TrimSpace(input[1:len(input)-1]) != ""
		}
	}
	return true
}

const maxToolJSONBytes = 128 << 10

type toolJSONMode int

const (
	toolJSONValue    toolJSONMode = iota // Encode structured input and results, including literal strings.
	toolJSONCode                         // Keep unstructured output as a copyable code block.
	toolJSONText                         // Keep unstructured result text as selectable prose.
	toolJSONExplicit                     // Accept JSON scalars and keep the original as code if formatting fails.
	toolJSONVerbatim                     // Detect JSON highlighting while leaving the output untouched.
)

type toolJSONRequest struct {
	value any
	mode  toolJSONMode
}

type toolJSONResult struct {
	text     string
	copyText string
	plain    bool
	filename string
}

func (d *desktop) chatToolJSONSection(ctx *n.Context, a c.ChatActivity, label string, value any, mode toolJSONMode, copyable bool) {
	d.chatPreparedToolJSON(ctx, a, label, toolJSONRequest{value: value, mode: mode}, func(ctx *n.Context, result toolJSONResult) {
		if result.plain {
			n.Text(ctx, result.text).Wrap().Selectable().FontSize(d.theme.UIFontSize)
			return
		}
		if !copyable {
			result.copyText = ""
		}
		d.chatToolCodeSection(ctx, label, result.text, "", result.copyText, result.filename)
	})
}

func (d *desktop) chatToolVerbatimOutput(ctx *n.Context, a c.ChatActivity, label, text, metadata, copyPrefix string) {
	d.chatPreparedToolJSON(ctx, a, label, toolJSONRequest{value: text, mode: toolJSONVerbatim}, func(ctx *n.Context, result toolJSONResult) {
		d.chatToolCodeSection(ctx, label, result.text, metadata, copyPrefix+result.copyText, result.filename)
	})
}

func (d *desktop) chatPreparedToolJSON(ctx *n.Context, a c.ChatActivity, label string, request toolJSONRequest, render func(*n.Context, toolJSONResult)) {
	if request.value == nil {
		return
	}
	// Large result blocks bypass formatting and stay immediately available in full.
	if text, ok := request.value.(string); ok && request.mode != toolJSONValue && len(text) > maxToolJSONBytes {
		render(ctx, literalToolJSON(text, request.mode))
		return
	}
	box := n.Column(ctx.Key(label)).FillWidth().MinWidth(0)
	state := n.Local(box, "formatted-json", func() toolJSONSection { return toolJSONSection{} })
	box.OnUnmount(func() {
		state.mounted, state.initialized = false, false
		state.pending = toolJSONRequest{}
	})
	state.mounted = true
	if !state.initialized || state.revision != a.UpdatedAt || state.activity != a.ID || state.mode != request.mode {
		if state.activity != a.ID {
			state.result = toolJSONResult{}
		}
		state.initialized, state.activity, state.revision = true, a.ID, a.UpdatedAt
		state.mode = request.mode
		state.pending = request
		state.generation++
		d.prepareToolJSON(state)
	}
	if state.result.text != "" {
		box.Children(func() { render(ctx.Key(label), state.result) })
	}
}

func literalToolJSON(text string, mode toolJSONMode) toolJSONResult {
	result := toolJSONResult{text: text, copyText: text, plain: mode == toolJSONText}
	if mode == toolJSONExplicit {
		result.filename = "result.json"
	}
	return result
}

// Each mounted section owns at most one formatting job plus its latest pending revision.
type toolJSONSection struct {
	activity, revision         string
	generation                 uint64
	initialized, mounted, busy bool
	mode                       toolJSONMode
	pending                    toolJSONRequest
	result                     toolJSONResult
}

func formatToolJSON(request toolJSONRequest) toolJSONResult {
	if text, ok := request.value.(string); ok {
		if request.mode == toolJSONVerbatim {
			result := literalToolJSON(text, request.mode)
			if json.Valid([]byte(text)) {
				result.filename = "result.json"
			}
			return result
		}
		trimmed := strings.TrimSpace(text)
		// Indent validates the whole document. Logs containing JSON fragments stay literal.
		if len(trimmed) != 0 && len(trimmed) <= maxToolJSONBytes &&
			(request.mode == toolJSONExplicit || trimmed[0] == '{' || trimmed[0] == '[') {
			var formatted bytes.Buffer
			if err := json.Indent(&formatted, []byte(trimmed), "", "  "); err == nil {
				return boundedToolJSON(formatted.Bytes(), trimmed)
			}
		}
		if request.mode != toolJSONValue {
			return literalToolJSON(text, request.mode)
		}
	}
	if raw, err := json.MarshalIndent(request.value, "", "  "); err == nil {
		return boundedToolJSON(raw, "")
	}
	return toolJSONResult{}
}

func boundedToolJSON(raw []byte, original string) toolJSONResult {
	if len(raw) <= maxToolJSONBytes {
		text := string(raw)
		return toolJSONResult{text: text, copyText: text, filename: "result.json"}
	}
	end := maxToolJSONBytes
	for !utf8.RuneStart(raw[end]) {
		end--
	}
	text := string(raw[:end]) + "…"
	return toolJSONResult{text: text, copyText: toolText(original, text), filename: "result.json"}
}

func (d *desktop) prepareToolJSON(state *toolJSONSection) {
	if state.busy || !state.mounted || state.pending.value == nil {
		return
	}
	value, generation := state.pending, state.generation
	state.pending, state.busy = toolJSONRequest{}, true
	go func() {
		result := formatToolJSON(value)
		mygo.RunOnMain(func() {
			state.busy = false
			if !state.mounted {
				return
			}
			if generation != state.generation {
				d.prepareToolJSON(state)
				return
			}
			if state.result != result {
				state.result = result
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
	picture := pictureSource{name: filepath.Base(path), load: load}
	if ok && d.chatWorktreeIsLocal(worktree) && !networkOrDevicePath(target.full) {
		// The agent may have changed the file since it looked at it.
		picture.locate = func() (pictureFile, error) { return pictureFile{path: target.full, private: true}, nil }
	}
	d.chatImagePreviewCard(ctx, view, picture, "", false, nil, chatImageCardOptions{toolThumbnail: true, activate: activate})
}

func (d *desktop) chatToolResourceImage(ctx *n.Context, view *chatView, source string) {
	box := n.Column(ctx).FillWidth()
	state := n.Local(box, "tool-media", func() chatMarkdownState { return chatMarkdownState{} })
	state.media = view.chatMedia()
	state.preview, state.chat = &view.attachmentPreview, d.pictureChat(view)
	state.worktree = view.worktreeID
	state.worktreePath = d.chatWorktreePath(view.worktreeID)
	state.width = box.LayoutBounds().W
	if target, ok := resolveChatPath(source, state.worktreePath, false); ok && target.inside {
		source = (&url.URL{Path: target.relative}).String()
	}
	state.mediaFrame++
	box.OnUnmount(func() { state.media.dropInterest(state, true) })
	box.Children(func() { d.chatMarkdownImageURL(ctx, state, source, d.tr.ChatResponseImageUnavailable(), true, false) })
	state.media.dropInterest(state, false)
}

func (d *desktop) chatToolResultBlocks(ctx *n.Context, view *chatView, a c.ChatActivity) {
	for i, block := range a.Tool.Results {
		key := ctx.Key(i)
		switch block.Kind {
		case "json":
			d.chatToolJSONSection(key, a, d.tr.ToolDetailsResult(), block.Text, toolJSONExplicit, true)
		case "text":
			d.chatToolJSONSection(key, a, d.tr.ToolDetailsResult(), block.Text, toolJSONText, true)
		case "code", "terminal", "diff":
			d.chatToolCodeSection(key, d.tr.ToolDetailsResult(), block.Text, "", block.Text, "result.json")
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
				d.chatImagePreviewCard(key, view, d.attachmentPicture(worktree, thread, item), item.ID, false, nil, chatImageCardOptions{hideTooltip: true, cache: chatAttachmentCacheKey(worktree, thread, item)})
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
		d.localPictureMenu(ctx, button, func() pictureSource {
			return pictureSource{name: "image.png", chat: d.pictureChat(view), load: func() ([]byte, error) { return base64.StdEncoding.DecodeString(data) }}
		})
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
		label := chatNamedToolLabel(toolText(row["name"]))
		if status := toolText(row["status"]); status == "failed" {
			label += " · " + d.tr.ChatResponseFailed()
		}
		if body := toolText(row["output"]); body != "" {
			d.chatToolVerbatimOutput(ctx.Key(id), a, label, body, "", "")
		} else {
			n.Text(ctx.Key(id), label).Wrap()
		}
	}
}
