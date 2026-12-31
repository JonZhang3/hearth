package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"math"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const chatInitPrompt = "Analyze this codebase and create or update an AGENTS.md file at its root. Document the commands to install dependencies, run the dev server, run tests, and typecheck; the project structure and where key modules live; and any architectural conventions a new contributor or coding agent should follow. Keep it concise and accurate to what the code actually does."

type chatComposerMenuState struct {
	opened              bool
	scroll              n.ScrollState
	selected            string
	reveal              bool
	keyboardScrollUntil time.Time
	pointerX, pointerY  float32
	pointerSeen         bool
	usageOpen           bool
	usagePopup          u.HoverCardState
	mcpOpen, mcpLoading bool
	mcpDialog           u.DialogState
	mcpServers          []c.ChatComposerMCPServer
	mcpError            error
	artwork             pluginArtwork

	closingItems                      []chatComposerAction
	closingSteps                      []composerAgentStep
	closingCategories                 []composerCategory
	resourcesLoading, resourcesFailed bool
	pendingInit                       func()
	caret, selectionEnd               int
	importing                         bool
	imports                           *attachmentImport
	trigger                           rune
	query                             string
	start, end                        int
	worktree, thread                  string
	cancel                            context.CancelFunc
	files                             []c.ChatPathMatch
	chats                             []c.ChatReferenceMatch
	plugins                           []c.ChatPlugin
	agents                            []composerAgent
	steps                             []composerAgentStep // The lists opened from an agent, last first to close.
	profiles                          []c.AgentModel      // The user's roles that match the query.
	agentSources                      []c.ModelSelection  // Where an agent's effort comes from, the first match first.
	allFiles                          bool                // "More files" was chosen for this query
	groups                            []string            // The groups @ has anything for, whatever was typed.
	category                          string              // The group chosen to be listed alone, or empty for all.
	listHeight, keptHeight            float32             // The list's height now, and the least it keeps while groups are switched.
	skills                            []c.ChatResource
	resourceKey                       composerResourceKey
	resourcesRequested                bool
	cancelResources                   context.CancelFunc
	loading, showPathLoading          bool
	failed, focusRetry                bool
	cursor                            int
	dismissed                         string
}

type composerResourceKey struct {
	thread, worktree, provider, account, model string
}

func (view *chatView) composerResourceKey() composerResourceKey {
	thread := &view.snapshot.Thread
	key := composerResourceKey{thread: thread.ID, worktree: thread.WorktreeID, account: string(thread.ProviderAccountID)}
	if desired := view.configuration.desired; desired != nil {
		key.provider, key.account, key.model = desired.ProviderInstanceID, string(desired.ProviderAccountID), desired.ModelID
		return key
	}
	if thread.ProviderInstanceID != nil {
		key.provider = *thread.ProviderInstanceID
	}
	if thread.ModelID != nil {
		key.model = *thread.ModelID
	}
	return key
}

// Keep the last successful inventory available while refreshing the same owner.
func (s *chatComposerMenuState) invalidateResources() {
	if s.cancelResources != nil {
		s.cancelResources()
		s.cancelResources = nil
	}
	s.resourcesRequested, s.resourcesLoading, s.resourcesFailed = false, false, false
}

type chatComposerAction struct {
	label, detail, icon         string
	reference                   c.ChatPathMatch
	selectItem                  func()
	id, group, hint, badge, art string
	plugin                      string // The plugin whose mark is the icon.
	provider                    string // The kind of Provider whose mark is the icon.
	portrait                    string // The picture of the role that is the icon, in place of the mark.
	trailing                    bool   // detail sits at the row's end and the label takes the rest
	open                        func() // Shows what else can be chosen for the item, on Tab.
	openHint                    string // What applies without opening it.
	searchRank                  int
}

// Slash search weighs action names, invocations and aliases before help text.
func composerActionRank(query string, item chatComposerAction, names []string) int {
	rank := 0
	for _, name := range append(names, item.label) {
		name = strings.ToLower(strings.TrimLeft(name, "/"))
		switch {
		case name == query:
			return 4
		case strings.HasPrefix(name, query):
			rank = max(rank, 3)
		case strings.Contains(name, query):
			rank = max(rank, 2)
		}
	}
	if rank == 0 && (strings.Contains(strings.ToLower(item.detail), query) || strings.Contains(strings.ToLower(item.hint), query)) {
		return 1
	}
	return rank
}

func (s *chatComposerMenuState) searchStatus() (loading, failed bool) {
	if s.trigger == '@' {
		return s.loading, s.failed
	}
	return s.resourcesLoading, s.resourcesFailed
}

func (s *chatComposerMenuState) close() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.pendingInit = nil
	s.opened, s.trigger = false, 0
	s.files, s.chats, s.plugins, s.agents, s.profiles, s.steps, s.allFiles = nil, nil, nil, nil, nil, nil, false
	s.groups, s.category = nil, ""
	s.query, s.worktree, s.thread = "", "", ""
	s.pointerSeen, s.focusRetry = false, false
	s.keyboardScrollUntil = time.Time{}
	if s.resourcesFailed {
		s.invalidateResources()
	}
	s.loading, s.showPathLoading, s.failed = false, false, false
}

func (d *desktop) updateComposerTrigger(view *chatView, anchor, caret int) {
	state := &view.composerMenu
	if state.opened && state.trigger != '@' {
		d.loadComposerSkills(view)
	}
	if state.opened && state.trigger == 0 {
		return
	}
	editor := view.composerRich.editor.doc.Text()
	text := []rune(editor.String())
	if state.opened && len(state.steps) > 0 && state.followStep(text, anchor, caret) {
		return
	}
	if anchor != caret || caret > len(text) {
		if state.trigger != 0 {
			state.close()
		}
		return
	}
	start := caret
	for start > 0 && !unicode.IsSpace(text[start-1]) {
		start--
	}
	if editor.ParagraphStyleAt(caret).CodeBlock || (caret > 0 && editor.AttributesAt(caret-1).Code) || start == caret || text[start] != '@' && text[start] != '/' {
		state.dismissed = ""
		if state.trigger != 0 {
			state.close()
		}
		return
	}
	query := string(text[start+1 : caret])
	if state.dismissed != "" && state.dismissed == string(text) {
		return
	}
	if state.opened && state.trigger == text[start] && state.query == query && state.start == start && state.worktree == view.snapshot.Thread.WorktreeID && state.thread == view.snapshot.Thread.ID {
		return
	}
	if state.opened && state.trigger == '/' && text[start] == '/' && state.start == start &&
		state.worktree == view.snapshot.Thread.WorktreeID && state.thread == view.snapshot.Thread.ID {
		state.query, state.end = query, caret
		state.resetSelection()
		return
	}
	if state.opened && state.trigger == '@' && text[start] == '@' && state.start == start &&
		state.thread == view.snapshot.Thread.ID && state.worktree == view.snapshot.Thread.WorktreeID {
		state.query, state.end = query, caret
		d.loadComposerReferences(view)
		return
	}
	state.close()
	state.opened, state.trigger, state.query, state.start, state.end = true, text[start], query, start, caret
	state.worktree, state.thread = view.snapshot.Thread.WorktreeID, view.snapshot.Thread.ID
	state.resetSelection()
	if state.trigger == '@' {
		d.loadComposerReferences(view)
	} else {
		d.loadComposerSkills(view)
	}
}

// canReferenceChats reports whether the agent of view can read other Chats, has
// the user's plugins and can give work to other agents: the one of a main Chat on this computer, where Hearth
// keeps all of them.
func (d *desktop) canReferenceChats(view *chatView) bool {
	if view == nil || view.snapshot == nil || view.snapshot.Thread.IsSideChat() || view.snapshot.Thread.CreatedBy == "agent" {
		return false
	}
	host, ok := d.chatViewHost(view)
	return ok && host.Kind == "local"
}

// loadComposerReferences searches the agents, plugins, files and Chats that match
// what follows @. All arrive together, so that the menu does not shift under the
// pointer.
func (d *desktop) loadComposerReferences(view *chatView) {
	state := &view.composerMenu
	if state.cancel != nil {
		state.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.cancel, state.loading, state.showPathLoading, state.failed = cancel, true, false, false
	// What was typed decides how high the list is from here on.
	state.keptHeight = 0
	thread, query, withChats := state.thread, state.query, d.canReferenceChats(view)
	search := c.ChatReferenceSearchInput{ThreadID: thread, WorktreeID: state.worktree, Query: query}
	usable := c.ChatPluginsRequest{ProviderInstanceID: view.composerResourceKey().provider}
	go func() {
		timer := time.NewTimer(150 * time.Millisecond)
		defer timer.Stop()
		status := time.AfterFunc(300*time.Millisecond, func() {
			mygo.RunOnMain(func() {
				if ctx.Err() == nil && len(state.files)+len(state.chats)+len(state.plugins)+len(state.agents)+len(state.profiles) == 0 {
					state.showPathLoading = true
					d.window.Invalidate()
				}
			})
		})
		defer status.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		var paths []c.ChatPathMatch
		var chats []c.ChatReferenceMatch
		var plugins []c.ChatPlugin
		var settings *c.ProviderApplicationSettings
		var chatsErr error
		var searches sync.WaitGroup
		if withChats {
			searches.Go(func() { chatsErr = d.client.Request(ctx, c.ChatReferenceSearchMethod, search, &chats) })
			// The rest of the menu works without the plugins.
			searches.Go(func() { _ = d.client.Request(ctx, "plugins.usable", usable, &plugins) })
			searches.Go(func() {
				if found, err := d.client.GetProviderApplicationSettings(ctx); err == nil {
					settings = found
				}
			})
		}
		err := d.client.Request(ctx, "chat.files.search", map[string]string{"threadId": thread, "query": query}, &paths)
		searches.Wait()
		mygo.RunOnMain(func() {
			defer cancel()
			if ctx.Err() != nil || !state.opened {
				return
			}
			state.cancel = nil
			state.groups = nil
			if withChats {
				state.groups = composerReferenceGroups(settings, d.chatHostCatalog(view), plugins)
			}
			state.files, state.chats, state.plugins, state.allFiles = paths, chats, matchingPlugins(plugins, query), false
			state.loading, state.showPathLoading, state.failed = false, false, err != nil || chatsErr != nil
			state.agents, state.profiles = nil, nil
			if withChats {
				state.profiles = matchingProfiles(settings, query)
				own := chatConfigurationInput(view)
				state.setAgents(d.chatHostCatalog(view), d.preferences.Current.AgentModels, c.ModelSelection{InstanceID: own.ProviderInstanceID, Model: own.ModelID, Options: own.ModelOptions}, settings)
			}
			if err != nil {
				state.files = nil
			}
			if chatsErr != nil {
				state.chats = nil
			}
			state.resetSelection()
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) loadComposerSkills(view *chatView) {
	state := &view.composerMenu
	key := view.composerResourceKey()
	if key != state.resourceKey {
		state.invalidateResources()
		state.resourceKey, state.skills, state.pendingInit = key, nil, nil
	}
	if state.resourcesRequested || key.provider == "" || key.thread == "" || key.worktree == "" || d.client == nil {
		return
	}
	state.resourcesLoading = true
	if view.configuration.desired != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.resourcesRequested, state.cancelResources = true, cancel
	go func() {
		var skills []c.ChatResource
		err := d.client.Request(ctx, "chat.skills.list", map[string]string{"worktreeId": key.worktree, "providerInstanceId": key.provider, "threadId": key.thread}, &skills)
		mygo.RunOnMain(func() {
			defer cancel()
			if ctx.Err() != nil || d.chat.views[key.thread] != view {
				return
			}
			if view.composerResourceKey() != key {
				state.invalidateResources()
				return
			}
			state.cancelResources = nil
			state.resourcesLoading, state.resourcesFailed = false, err != nil
			if err == nil {
				state.skills = skills
			}
			if state.opened && state.trigger != '@' {
				d.window.Invalidate()
			}
		})
	}()
}

func (s *chatComposerMenuState) resetSelection() {
	s.selected, s.cursor, s.reveal = "", 0, false
	s.scroll.Y = 0
}

func (s *chatComposerMenuState) syncSelection(items []chatComposerAction) {
	for i, item := range items {
		if item.id == s.selected {
			s.cursor = i
			return
		}
	}
	s.resetSelection()
	if len(items) > 0 {
		s.selected = items[0].id
	}
}

// matchingPlugins keeps the accounts whose plugin or name starts with query.
func matchingPlugins(plugins []c.ChatPlugin, query string) []c.ChatPlugin {
	query = strings.ToLower(query)
	return slices.DeleteFunc(plugins, func(plugin c.ChatPlugin) bool {
		return !strings.HasPrefix(strings.ToLower(plugin.Name), query) &&
			(plugin.Number == 0 || !strings.HasPrefix(strings.ToLower(plugin.Account.Name), query))
	})
}

// Files shown before "More files" when there is more than files to list: a few
// of each before anything is typed, then more of what was searched for.
const (
	composerFilesBeforeTyping = 3
	composerFilesSearched     = 5
	composerChatsBeforeTyping = 3
)

// composerFileID tells apart the files of all folders.
func composerFileID(match c.ChatPathMatch) string { return "file:" + cmp.Or(match.Target, match.Path) }

// composerReferenceActions lists what @ can reference: roles, agents, plugins, files, then
// Chats. Agents and plugins are few and match only by the start of a name, so they
// come first and hardly ever keep Return from picking a file.
func (d *desktop) composerReferenceActions(view *chatView) []chatComposerAction {
	state := &view.composerMenu
	if len(state.steps) > 0 {
		return d.composerStepActions(view)
	}
	if group := state.shownCategory(); group != "" {
		items := d.composerGroupActions(view, group)
		for i := range items {
			items[i].group = "" // The tab names it already.
		}
		return items
	}
	files, chats := state.files, state.chats
	shown := composerFilesSearched
	if state.query == "" {
		shown, chats = composerFilesBeforeTyping, chats[:min(len(chats), composerChatsBeforeTyping)]
	}
	filesGroup, more := "", false
	if len(chats)+len(state.plugins)+len(state.agents)+len(state.profiles) > 0 {
		filesGroup = "files" // Files alone need no heading.
		// A single hidden file takes no more room than the row that shows it.
		if more = !state.allFiles && len(files) > shown+1; more {
			files = files[:shown]
		}
	}
	items := slices.Concat(d.composerGroupActions(view, "profiles"), d.composerGroupActions(view, "agents"), d.composerGroupActions(view, "plugins"))
	for _, match := range files {
		items = append(items, d.composerFileAction(view, match, filesGroup))
	}
	if more {
		next := state.files[shown]
		items = append(items, chatComposerAction{
			id: "more-files", group: filesGroup, label: d.tr.ChatComposerMoreFiles(), icon: "ArrowDown01Icon",
			selectItem: func() {
				// The menu stays open with the first file this adds selected.
				state.allFiles, state.selected, state.reveal = true, composerFileID(next), true
				d.window.Invalidate()
			},
		})
	}
	for _, match := range chats {
		items = append(items, d.composerChatAction(view, match))
	}
	return items
}

// composerGroupActions lists everything in one group that matches what was typed.
func (d *desktop) composerGroupActions(view *chatView, group string) []chatComposerAction {
	state := &view.composerMenu
	var items []chatComposerAction
	switch group {
	case "profiles":
		for _, role := range state.profiles {
			items = append(items, d.composerProfileAction(view, role))
		}
	case "agents":
		for _, agent := range state.agents {
			items = append(items, d.composerAgentAction(view, agent))
		}
	case "plugins":
		for _, plugin := range state.plugins {
			items = append(items, d.composerPluginAction(view, plugin))
		}
	case "files":
		for _, match := range state.files {
			items = append(items, d.composerFileAction(view, match, group))
		}
	case "chats":
		for _, match := range state.chats {
			items = append(items, d.composerChatAction(view, match))
		}
	}
	return items
}

// composerPluginAction is the row of a plugin's account. The account is named only
// next to another one.
func (d *desktop) composerPluginAction(view *chatView, plugin c.ChatPlugin) chatComposerAction {
	label, account := d.chatPluginLabel(plugin)
	reference := c.NewPluginReference(uuid.NewString(), plugin.ID, plugin.Account.ID, label)
	return chatComposerAction{
		id: "service:" + plugin.Account.ID, group: "plugins", label: plugin.Name, detail: account, trailing: true, plugin: plugin.ID,
		selectItem: func() { d.replaceComposerSuggestion(view, "@"+label+" ", &reference, "", "") },
	}
}

// composerFileAction is the row of a file or folder, under the heading of group.
func (d *desktop) composerFileAction(view *chatView, match c.ChatPathMatch, group string) chatComposerAction {
	// With several folders, all paths start with the name of theirs.
	full := path.Join(match.Folder, match.Path)
	parent := strings.TrimSuffix(strings.TrimSuffix(full, path.Base(full)), "/")
	return chatComposerAction{
		id: composerFileID(match), group: group, label: path.Base(full), detail: parent, reference: match,
		selectItem: func() {
			d.replaceComposerSuggestion(view, "@"+match.Name()+" ", composerFileReference(match), "", "")
		},
	}
}

// composerChatAction is the row of another Chat, with its Project if that is not
// the current one.
func (d *desktop) composerChatAction(view *chatView, match c.ChatReferenceMatch) chatComposerAction {
	reference := composerChatReference(match)
	detail := ""
	if at, err := time.Parse(time.RFC3339Nano, match.SortAt); err == nil {
		detail = d.chatReferenceAge(at, time.Now())
	}
	if project := d.projectForWorktree(match.WorktreeID); project != nil && !project.Standalone() && project.Project.ID != d.sidebarProjectID(view.composerMenu.worktree) {
		detail = strings.TrimSuffix(project.Project.Name+" · "+detail, " · ")
	}
	return chatComposerAction{
		id: "chat:" + match.ThreadID, group: "chats", label: reference.Label, detail: detail, trailing: true, icon: chatReferenceIcon,
		selectItem: func() { d.replaceComposerSuggestion(view, "@"+reference.Label+" ", reference, "", "") },
	}
}

// chatReferenceAge tells when a Chat was last used: the time passed today, and
// calendar days before that.
func (d *desktop) chatReferenceAge(at, now time.Time) string {
	passed := max(0, now.Sub(at))
	year, month, day := now.Local().Date()
	switch {
	case passed < time.Minute:
		return d.tr.NavigationAgentTimeJustNow()
	case passed < time.Hour:
		return intl.FormatRelativeTime(d.tr.Locale, -math.Floor(passed.Minutes()), intl.RelativeMinute, intl.RelativeTimeOptions{})
	case !at.Before(time.Date(year, month, day, 0, 0, 0, 0, time.Local)):
		return intl.FormatRelativeTime(d.tr.Locale, -math.Floor(passed.Hours()), intl.RelativeHour, intl.RelativeTimeOptions{})
	}
	return skillUsedAgo(d.tr.Locale, at, now)
}

func (d *desktop) composerActions(view *chatView) []chatComposerAction {
	state, tr := &view.composerMenu, d.tr
	if !state.opened {
		return nil
	}
	finish := func(text string) { d.replaceComposerSuggestion(view, text, nil, "", "") }
	if state.trigger == '@' {
		return d.composerReferenceActions(view)
	}
	query := strings.ToLower(strings.TrimSpace(state.query))
	var items []chatComposerAction
	add := func(item chatComposerAction, names ...string) {
		if state.trigger == '/' && state.start > 0 && item.group != "skills" && item.group != "plugins" {
			return
		}
		if query != "" {
			item.searchRank = composerActionRank(query, item, names)
		}
		if query == "" || item.searchRank > 0 {
			items = append(items, item)
		}
	}
	modelMenu := func() {
		finish("")
		view.configuration.open = true
		view.configuration.screen = "main"
		d.loadChatCatalog()
	}
	add(chatComposerAction{id: "attachment", label: tr.ChatComposerUploadAttachment(), detail: tr.ChatComposerUploadAttachmentDescription(), icon: "Attachment01Icon", selectItem: func() {
		finish("")
		d.chooseComposerAttachments(view)
	}}, "attachment", "upload", "image", "file")
	add(chatComposerAction{id: "model", label: tr.ChatModel(), detail: tr.ChatComposerSelectModel(), icon: "CpuIcon", selectItem: modelMenu}, "model")
	selection := chatConfigurationInput(view)
	entry, model := selectedChatModel(d.chatCatalogEntries(view), selection)
	isNativeInit := func(resource c.ChatResource) bool {
		return resource.PluginOwner == nil && strings.EqualFold(resource.Name, "init") &&
			(resource.Kind == "command" || entry != nil && entry.Kind == "claude" && resource.Execution == "native" && resource.Invocation == "init")
	}
	nativeInit := ""
	for _, resource := range state.skills {
		if isNativeInit(resource) {
			nativeInit = resource.Name
			break
		}
	}
	add(chatComposerAction{id: "init", label: tr.ChatComposerInit(), detail: tr.ChatComposerInitDescription(), icon: "FileEditIcon", selectItem: func() {
		if state.resourcesLoading {
			doc := view.composerRich.editor.doc
			version := doc.Version()
			anchor, caret := doc.Selection()
			state.pendingInit = func() {
				a, b := doc.Selection()
				if doc != view.composerRich.editor.doc || version != doc.Version() || anchor != a || caret != b {
					return
				}
				for _, action := range d.composerActions(view) {
					if action.id == "init" {
						action.selectItem()
						return
					}
				}
			}
			return
		}
		if nativeInit != "" {
			d.replaceComposerSuggestion(view, "/"+nativeInit+" ", nil, "", nativeInit)
			return
		}
		finish(chatInitPrompt)
	}}, "init")
	if entry != nil && entry.Snapshot.SupportsPlan != nil && *entry.Snapshot.SupportsPlan && (entry.Kind != "opencode" || slices.ContainsFunc(state.skills, func(r c.ChatResource) bool { return r.Kind == "agent" && strings.EqualFold(r.Name, "plan") })) {
		label, detail := tr.ChatPlanMode(), tr.ChatComposerPlanModeDescription()
		if entry.Kind == "claude" {
			label, detail = tr.ChatPermissionClaudePlan(), tr.ChatPermissionClaudePlanDescription()
		}
		add(chatComposerAction{id: "plan", label: label, detail: detail, icon: "Task01Icon", selectItem: func() { finish(""); d.toggleChatPlan(view) }}, "plan")
	}
	canCompact := d.composerCanCompact(view, entry)
	if canCompact && view.snapshot.Thread.MessageCount > 0 && view.snapshot.Thread.Status != "running" && !composerCompacting(view) {
		add(chatComposerAction{id: "compact", label: tr.ChatComposerCompact(), detail: tr.ChatComposerCompactDescription(), icon: "SodaCanCrushedIcon", selectItem: func() { finish(""); d.compactComposerChat(view) }}, "compact")
	}
	if d.canClearChat(view) {
		add(chatComposerAction{id: "clear", label: tr.ChatComposerClear(), detail: tr.ChatComposerClearDescription(), icon: "EraserIcon", selectItem: func() {
			finish("")
			if strings.TrimSpace(view.input) == "" {
				d.discardComposerDraft(view)
			}
			d.clearChat(view)
		}}, "clear", "new", "reset")
	}

	if model != nil && core.ModelHasFastMode(model) {
		add(chatComposerAction{id: "fastMode", label: tr.ChatComposerFastMode(), detail: tr.ChatComposerFastModeDescription(), icon: "ZapIcon", selectItem: func() {
			finish("")
			next := core.ToggleFastModeSelection(c.ModelSelection{InstanceID: selection.ProviderInstanceID, Model: selection.ModelID, Options: selection.ModelOptions}, *model)
			selection.ModelOptions = next.Options
			d.configureChat(view, selection)
		}}, "fast")
	}
	if model != nil && len(model.ReasoningEfforts) > 0 {
		add(chatComposerAction{id: "reasoning", label: tr.SettingsReasoningEffort(), detail: tr.ChatComposerReasoningEffortDescription(), icon: "Brain01Icon", selectItem: modelMenu}, "reasoning effort")
	}
	if d.canOpenSideChat(view) {
		add(chatComposerAction{id: "side", label: tr.ChatSideMenuLabel(), detail: tr.ChatSideMenuDescription(), icon: "BubbleChatQuestionIcon", selectItem: func() {
			finish("")
			d.openNewSideChat(view, "")
		}}, "side", "btw", "fork")
	}
	if d.composerCanShowMCP(view, entry) {
		add(chatComposerAction{id: "mcp", label: tr.ChatComposerMcp(), detail: tr.ChatComposerMcpDescription(), icon: "PlugIcon", selectItem: func() { finish(""); view.focusComposer = false; d.openComposerMCP(view) }}, "mcp")
	}

	for _, group := range []string{"plugins", "commands", "skills"} {
		for _, skill := range state.skills {
			if isNativeInit(skill) {
				continue
			}
			if skill.Kind == "command" && group == "commands" {
				if canCompact && strings.EqualFold(skill.Name, "compact") {
					continue
				}
				names := []string{skill.Name, skill.Invocation}
				if skill.Aliases != nil {
					names = append(names, *skill.Aliases...)
				}
				hint := ""
				if skill.ArgumentHint != nil {
					hint = *skill.ArgumentHint
				}
				add(chatComposerAction{hint: hint, id: "command:" + skill.Name, label: skill.Name, detail: skill.Description, icon: "SourceCodeIcon", group: group, selectItem: func() { d.replaceComposerSuggestion(view, "/"+skill.Name+" ", nil, "", skill.Name) }}, names...)
				continue
			}
			if group == "commands" || skill.Kind != "skill" || (skill.PluginOwner != nil) != (group == "plugins") {
				continue
			}
			item := chatComposerAction{id: "skill:" + skill.Invocation, label: skill.Name, detail: skill.Description, icon: "BookOpen02Icon", group: group,
				selectItem: func() {
					name := strings.TrimLeft(skill.Invocation, "/")
					command := ""
					if skill.Execution == "native" && skill.PluginOwner == nil {
						command = name
					}
					d.replaceComposerSuggestion(view, "/"+name+" ", nil, name, command)
				}}
			if skill.ArgumentHint != nil {
				item.hint = *skill.ArgumentHint
			}
			if skill.PluginOwner != nil {
				item.id = "plugin:" + skill.PluginOwner.ComponentID
				item.icon = "PuzzleIcon"
				if skill.DisplayName != nil {
					item.label = *skill.DisplayName
				}
				if skill.Icon != nil {
					item.art = *skill.Icon
				}
				if skill.QuickAction != nil && *skill.QuickAction == "simplify" {
					item.label, item.detail = tr.ChatComposerSimplify(), tr.ChatComposerSimplifyDescription()
				}
			} else if skill.Scope != nil {
				item.badge = map[string]string{"builtin": tr.ChatComposerSkillScopesBuiltin(), "managed": tr.ChatComposerSkillScopesManaged(), "personal": tr.ChatComposerSkillScopesPersonal(), "plugin": tr.ChatComposerSkillScopesPlugin(), "project": tr.ChatComposerSkillScopesProject()}[*skill.Scope]
			}
			names := []string{skill.Name, skill.Invocation}
			if skill.Aliases != nil {
				names = append(names, *skill.Aliases...)
			}
			add(item, names...)
		}
	}
	if query != "" {
		slices.SortStableFunc(items, func(a, b chatComposerAction) int { return cmp.Compare(b.searchRank, a.searchRank) })
	}
	return items
}

// chatComposerActionTrigger sits before the input in the Composer row, so it
// hands focus back through focusComposer rather than the input element.
func (d *desktop) chatComposerActionTrigger(ctx *n.Context, view *chatView, disabled bool) {
	state, t, tr := &view.composerMenu, d.theme, d.tr
	open := state.opened && state.trigger == 0
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerOpenActions(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled, Expanded: open, Popup: n.PopupListBox, Children: func() {
		n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16)
	}}).Radius(u.RadiusLG).KeepFocus().DimDisabled(false) // Sending locks it only briefly.
	if open {
		trigger.Background(t.Tokens.Color("state-selected"))
	} else {
		t.Tooltip(ctx, trigger, tr.ChatComposerOpenActions())
	}
	if trigger.Clicked() {
		state.dismissed = view.composerRich.editor.doc.Text().String()
		state.close()
		if !open {
			a, b := view.composerRich.editor.doc.Selection()
			state.caret, state.selectionEnd = min(a, b), max(a, b)
			state.opened = true
			state.worktree, state.thread = view.snapshot.Thread.WorktreeID, view.snapshot.Thread.ID
			state.resetSelection()
			d.loadComposerSkills(view)
		}
		view.focusComposer = true
		ctx.AnimationFrame()
	}
}

func (d *desktop) chatComposerActionDrawer(ctx *n.Context, view *chatView, composer, input n.Element, interactive bool) {
	state, t, tr := &view.composerMenu, d.theme, d.tr
	if state.opened && (!interactive || composer.PressedOutside() || !composer.FocusWithin() && !input.Focused()) {
		state.dismissed = view.composerRich.editor.doc.Text().String()
		state.close()
	}
	if state.opened && state.pendingInit != nil && !state.resourcesLoading {
		apply := state.pendingInit
		state.pendingInit = nil
		apply()
		ctx.AnimationFrame()
	}
	open := state.opened
	pathPending := state.trigger == '@' && state.loading
	showGroups := state.trigger != '/' || strings.TrimSpace(state.query) == ""
	items, steps, categories := state.closingItems, state.closingSteps, state.closingCategories
	if open {
		items = d.composerActions(view)
		if pathPending && len(items) == 0 && !state.showPathLoading {
			return
		}
		state.syncSelection(items)
		steps, categories = state.steps, d.composerCategories(state)
		state.closingItems, state.closingSteps, state.closingCategories = items, steps, categories
	}
	target := float32(0)
	if open {
		target = 1
	}
	duration, ease := 150*time.Millisecond, n.CubicBezier(.7, 0, .84, 0)
	if open {
		duration, ease = 200*time.Millisecond, n.CubicBezier(.16, 1, .3, 1)
	}
	pose := composer.AnimateTo("actions", target, n.Animation{Duration: duration, Ease: ease})
	if ctx.Preferences().ReduceMotion {
		pose = target
	}
	if !open && pose <= 0 {
		state.closingItems, state.closingSteps, state.closingCategories = nil, nil, nil
		return
	}
	const overlap = float32(17)
	// The list keeps inset to the drawer's edges and, once scrolled to its end,
	// to the Composer, whose border covers one more point of the drawer.
	const inset, bottomInset = float32(8), overlap + 1 + 8
	// The Composer's own border box determines the drawer width, even as the lane resizes.
	panel := n.Column(ctx.Key("action-drawer")).Absolute().Left(22).Right(22).BottomPercent(100).
		Margin(0, 0, -overlap, 0).ZIndex(-2).MinWidth(0).Radius(u.RadiusXL, u.RadiusXL, 0, 0).BorderWidth(1, 1, 0, 1).
		BorderColor(t.Tokens.Color("edge-strong")).Clip().
		Transition(n.ElementTransition{Height: true, Position: true, Duration: 200 * time.Millisecond, Ease: n.EaseOut}).
		IgnoreInput(!open).AccessHidden(!open).Opacity(pose).Translate(0, 8*(1-pose))
	t.Tokens.Elevate(panel, "floating")
	// Keyboard navigation keeps ownership until the pointer actually moves again.
	x, y, _ := panel.PointerPosition()
	x, y = panel.LocalToWindow(x, y)
	pointerMoved := state.pointerSeen && (x != state.pointerX || y != state.pointerY)
	state.pointerX, state.pointerY, state.pointerSeen = x, y, open
	panel.Draw(func(p *n.Painter, r n.Rect) {
		u.PaintGlass(p, r, u.RadiusXL, [4]float32{u.RadiusXL, u.RadiusXL, 0, 0}, 16, t.Tokens.Color("popover"), .66)
	})
	limit := float32(288)
	if state.trigger == '@' {
		limit = 400 // Room for a few plugins, files and Chats.
	}
	// The drawer ends below the Tabs, which would cover its first rows.
	available := max(0, min(limit+bottomInset-overlap, composer.Bounds().Y-view.top-8+overlap))
	if composer.Bounds().H == 0 {
		ctx.AnimationFrame()
	}
	loading, failed := state.searchStatus()
	keyboardScrollFor := state.keyboardScrollUntil.Sub(ctx.Now())
	showScrollbar := open && keyboardScrollFor > 0
	if showScrollbar {
		ctx.After(keyboardScrollFor)
	}
	panel.Children(func() {
		top, least := inset, float32(0)
		if len(categories) > 0 {
			tabs := d.composerCategoryTabs(ctx, state, categories, open)
			available -= tabs.LayoutBounds().H
			// Switching groups leaves the tabs where they are.
			top, least = 4, min(state.keptHeight, max(1, available))
		}
		list := t.CommandList(ctx, tr.ChatComposerSuggestions(), least, max(1, available)).
			Padding(top, inset, bottomInset, inset).TrackScroll(&state.scroll).Busy(open && loading).
			KeepScrollbars(showScrollbar)
		input.Controls(list)
		height := list.LayoutBounds().H
		state.listHeight = height
		if height > overlap {
			white := n.RGB(255, 255, 255)
			top := float32(0)
			bottom := min(1, overlap/height)
			if state.scroll.Y > 1 {
				top = min(24/height, .5)
			}
			if state.scroll.MaxY-state.scroll.Y > 1 {
				bottom = min((overlap+24)/height, 1-top)
			}
			list.MaskLinearGradient(n.LinearGradient{Angle: 180, Stops: []n.GradientStop{
				{Color: white.Alpha(0), At: 0}, {Color: white, At: top}, {Color: white, At: 1 - bottom},
				{Color: white.Alpha(0), At: 1 - min(1, overlap/height)}, {Color: white.Alpha(0), At: 1},
			}})
		}
		list.Children(func() {
			if len(steps) > 0 {
				d.composerStepHeader(ctx, view, steps[len(steps)-1], open)
			}
			group, hoveredIndex := "", -1
			for i, item := range items {
				if showGroups && item.group != group {
					group = item.group
					title := item.group // The Provider of a model.
					if len(steps) == 0 {
						title = d.composerGroupTitle(group)
					}
					n.Row(ctx.Key("group:"+group)).FillWidth().Padding(12, 8, 4, 8).AlignItems(n.Center).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
						n.Text(ctx, title).SingleLine().Grow(1).MinWidth(0).FontWeight(500)
					})
				}
				row := d.theme.ButtonBase(ctx.Key(item.id), false).KeepFocus().Role(n.RoleOption).
					IgnoreInput(pathPending).AccessHidden(pathPending).
					Label(strings.TrimSpace(item.label+" "+item.detail)).Row().FillWidth().Height(32).Radius(u.RadiusLG).
					Padding(0, 10).Gap(8).AlignItems(n.Center).FontWeight(400).FontSize(t.UIFontSize)
				if !pathPending && row.Hovered() && pointerMoved {
					hoveredIndex = i
				}
				selected := state.selected == item.id
				row.AccessSelected(selected)
				if selected {
					row.Background(t.Tokens.Color("popover").MixOklab(t.Tokens.Color("foreground"), .06))
					if open && !pathPending {
						input.ActiveDescendant(row)
						if state.reveal {
							r, viewport := row.Bounds(), list.Bounds()
							if r.H > 0 && viewport.H > 0 {
								inset := min(24, max(0, (viewport.H-r.H)/2))
								top, bottom := viewport.Y, viewport.Y+viewport.H-min(overlap, max(0, viewport.H-r.H))
								if state.scroll.Y > 0 {
									top += inset
								}
								if state.scroll.Y < state.scroll.MaxY {
									bottom = max(top+r.H, bottom-inset)
								}
								if state.cursor == 0 {
									state.scroll.Y = 0
								} else if r.Y < top {
									state.scroll.Y = max(0, state.scroll.Y+r.Y-viewport.Y-inset)
								} else if r.Y+r.H > bottom {
									state.scroll.Y = min(state.scroll.MaxY, state.scroll.Y+r.Y+r.H-bottom)
								}
								state.reveal = false
								ctx.AnimationFrame()
							} else {
								ctx.AnimationFrame()
							}
						}
					}
				}
				opened := false
				row.Children(func() {
					if item.portrait != "" {
						d.agentPortrait(ctx, item.portrait, item.provider, 22)
					} else if len(steps) == 0 {
						n.Box(ctx).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
							if item.reference.Kind != "" {
								if item.reference.Kind == "directory" {
									n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(16, 16)
								} else {
									fileicons.Draw(ctx, item.reference.Path, t.Tokens.Dark)
								}
								return
							}
							if item.provider != "" {
								d.agentMark(ctx, item.provider, 16)
								return
							}
							if item.plugin != "" {
								mark, brand := d.pluginGlyph(item.plugin, t.Tokens.Color("foreground"))
								n.Icon(ctx, mark).Size(16, 16).TextColor(brand)
								return
							}
							if image := state.artwork.image(item.art); image != nil {
								n.Image(ctx, image).Fill()
								return
							}
							n.Icon(ctx, icons.Get(item.icon, false)).Size(16, 16)
						})
					}
					label := n.Text(ctx, item.label).SingleLine()
					if item.trailing {
						label.Grow(1).MinWidth(0)
						n.Text(ctx, item.detail).SingleLine().Shrink(0).MaxWidthPercent(40).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
						return
					}
					label.MaxWidthPercent(45)
					if item.hint != "" {
						n.Text(ctx, item.hint).SingleLine().MaxWidthPercent(30).TextColor(t.Tokens.Color("muted-foreground"))
					}
					n.Text(ctx, item.detail).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
					if item.badge != "" {
						n.Text(ctx, item.badge).SingleLine().Shrink(0).Padding(2, 8).Radius(u.RadiusSM).Border(1, t.Tokens.Color("edge")).FontSize(t.UIFontSize * .78).TextColor(t.Tokens.Color("muted-foreground"))
					}
					if selected && item.open != nil {
						opened = d.composerOpenButton(ctx, item)
					}
				})
				if opened && open && !pathPending {
					item.open()
					ctx.AnimationFrame()
				} else if open && !pathPending && row.Clicked() {
					item.selectItem()
					ctx.AnimationFrame()
				}
			}
			if open && state.opened && hoveredIndex >= 0 && state.selected != items[hoveredIndex].id {
				state.cursor, state.selected, state.reveal = hoveredIndex, items[hoveredIndex].id, false
				ctx.AnimationFrame()
			}
			if open && failed {
				n.Row(ctx).FillWidth().Padding(6, 8).Gap(8).AlignItems(n.Center).Children(func() {
					n.Text(ctx, tr.ChatComposerSearchFailed()).Grow(1).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
					retry := t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerRetrySearch(), Variant: u.ButtonGhost, Size: "sm"})
					if state.focusRetry {
						state.focusRetry = false
						retry.Focus()
					}
					if retry.Clicked() {
						if state.trigger == '@' {
							d.loadComposerReferences(view)
						} else {
							state.invalidateResources()
							d.loadComposerSkills(view)
						}
						input.Focus()
					}
				})
			} else if open && len(items) == 0 {
				if loading {
					n.Text(ctx, tr.ChatComposerSearching()).Padding(8, 10).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
				} else if len(steps) > 0 && steps[len(steps)-1].model == nil {
					t.CommandEmpty(ctx, tr.ChatComposerNoMatchingModels()).Role(n.RoleStatus)
				} else {
					t.CommandEmpty(ctx, tr.ChatComposerNoResults()).Role(n.RoleStatus)
				}
			}
		})
	})
}

// pluginArtwork decodes bundled plugin data-URL icons once per URL.
type pluginArtwork map[string]n.ImageSource

func (a *pluginArtwork) image(data string) n.ImageSource {
	if data == "" {
		return nil
	}
	if image, ok := (*a)[data]; ok {
		return image
	}
	if *a == nil {
		*a = pluginArtwork{}
	}
	var image n.ImageSource
	_, encoded, _ := strings.Cut(data, ",")
	if bytes, err := base64.StdEncoding.DecodeString(encoded); err == nil {
		image, _ = n.DecodeImage(bytes)
	}
	(*a)[data] = image
	return image
}

func hasComposerContext(view *chatView) bool {
	return view.presentedDraft().strip.hasContext
}
