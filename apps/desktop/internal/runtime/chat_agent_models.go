package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// chatNotes is what a message tells its Provider beside itself, and what the message
// records of it once the Provider took it.
type chatNotes struct {
	text    string // The notes themselves, empty if there is nothing new to tell.
	models  string // The list of models they bring; see agentModelNote.
	folders string // The list of folders they bring; see folderNote.
}

// noNote is the identity of a list that has nothing in it.
const noNote = "none"

// The kinds of notes, which tell them from other system messages in a session.
const (
	agentModelsNote    = "agent-models"
	projectFoldersNote = "project-folders"
)

// chatNotes collects what the session, nil for a new one, of a Provider of this kind has
// yet to learn.
func (service *ChatService) chatNotes(ctx context.Context, kind string, thread c.ChatThread, native *chatNativeSession, cwd string) (notes chatNotes, err error) {
	models, identity, err := service.agentModelNote(ctx, thread, native)
	if err != nil {
		return notes, err
	}
	folders, listed, err := service.folderNote(ctx, kind, thread, native, cwd)
	if err != nil {
		return notes, err
	}
	return chatNotes{text: strings.TrimSpace(folders + "\n\n" + models), models: identity, folders: listed}, nil
}

// record keeps with a message what its Provider learned from it.
func (n chatNotes) record(message *c.ChatMessage) {
	message.AgentModels, message.ProjectFolders = n.models, n.folders
}

// addCodexNotes puts the notes into the history of a Codex thread, in front of the
// message they go with. As the developer's words they show in no app that lists the
// thread, and never give it its name. It returns false if this Codex does not take
// them, so that the message has to bring them. A second attempt does no harm: a
// list replaces any earlier one.
func addCodexNotes(ctx context.Context, client *codex.Client, thread string, notes chatNotes) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, handoffAddLimit)
	defer cancel()
	err := client.AddHistory(ctx, thread, []codex.HistoryMessage{{Role: "developer", Text: notes.text}})
	var refused *codex.RPCError
	if errors.As(err, &refused) {
		return false, nil
	}
	return err == nil, err
}

// withoutNotes is the text of a message as the user wrote it, from a session whose
// Provider keeps the notes as a part of the message.
func withoutNotes(text string) string {
	for {
		start := strings.LastIndex(text, c.ChatSystemMessageOpen)
		if start < 0 {
			return text
		}
		var note struct{ Kind string }
		block := strings.TrimSpace(text[start:])
		if !c.IsChatSystemMessage(block) || c.ReadChatSystemMessage(block, &note) != nil || note.Kind != agentModelsNote && note.Kind != projectFoldersNote {
			return text
		}
		text = strings.TrimSpace(text[:start])
	}
}

// knownNote is the identity of the list that the session was last told, which messages
// keep in a field of theirs, or noNote.
func (service *ChatService) knownNote(ctx context.Context, thread c.ChatThread, native *chatNativeSession, field string) (string, error) {
	// A session that has yet to take a message of the Chat knows nothing.
	if native == nil || native.HandoffPending && native.HandoffFrom == 0 {
		return noNote, nil
	}
	return service.storage.knownNote(ctx, thread.ID, *thread.ProviderInstanceID, field)
}

// roleInstructions is what a Chat that works as one of the user's roles adds to
// its Provider's system instructions. It is empty for any other Chat, and for a
// role without instructions of its own. A side chat only asks about its parent.
func roleInstructions(thread c.ChatThread) string {
	if thread.Profile == nil || thread.Profile.Instructions == "" || thread.IsSideChat() {
		return ""
	}
	return fmt.Sprintf("The user set you up as the role %q. These are the user's own instructions for how you work; follow them for every task in this conversation:\n\n%s", thread.Profile.Name, thread.Profile.Instructions)
}

// agentModelNote is what a message tells its Provider about the user's list of
// models beside the message itself, and the identity recorded with the message
// once the Provider took it. Both are empty if the session knows the list.
//
// The list goes with a message and not in a session's instructions, which every
// Provider keeps as they were when the session began. The message is the only
// record that the session knows it: a rewind that takes the message back also
// takes back that record, and so does a compaction, which may drop the text.
//
// A child gets no list, also one that works as a role; see roleInstructions.
func (service *ChatService) agentModelNote(ctx context.Context, thread c.ChatThread, native *chatNativeSession) (note, identity string, err error) {
	if thread.IsSideChat() || thread.CreatedBy == "agent" || thread.ProviderInstanceID == nil {
		return "", "", nil
	}
	if note, identity, err = service.agentModelList(); err != nil {
		return "", "", err
	}
	known, err := service.knownNote(ctx, thread, native, "agentModels")
	if err != nil || known == identity {
		return "", "", err
	}
	return note, identity, nil
}

// agentModelList is the user's list of models and roles as an agent reads it, and
// its identity, which is noNote for an empty list.
func (service *ChatService) agentModelList() (note, identity string, err error) {
	settings, err := service.storage.GetProviderApplicationSettings()
	if err != nil {
		return "", "", err
	}
	type entry struct {
		// Profile is the name of a role. Its instructions are left out: the
		// agent only decides who gets the work.
		Profile string `json:"profile,omitempty"`
		Agent   string `json:"agent"`
		Model   string `json:"model"`
		Effort  string `json:"effort,omitempty"`
		Suits   string `json:"suits,omitempty"`
	}
	payload := struct {
		Kind   string  `json:"kind"`
		Note   string  `json:"note"`
		Models []entry `json:"models,omitempty"`
	}{Kind: agentModelsNote, Note: "The user removed the list of models that suit certain work. Any earlier list no longer applies."}
	if len(settings.AgentModels) > 0 {
		payload.Note = "From the user's settings, not part of the message: which models suit which work. It replaces any earlier list. " +
			"The user explicitly asks for this delegation: when a task, or a separable part of it, clearly matches what a model suits, give it to that model with create_agent, passing agent, model and effort as listed. " +
			"An entry with a profile is a role, which the app calls a Hearthmate (伙伴, 夥伴, 仲間) and so should you: pass only its profile, and use it as well when the user asks for the role by name. " +
			"Do the work yourself when nothing matches or you are the model of an entry without a profile; give a role its work even if you are its model. What the user says in this chat comes first."
		for _, model := range settings.AgentModels {
			payload.Models = append(payload.Models, entry{model.Name, model.Model.InstanceID, model.Model.Model, cmp.Or(core.GetReasoningEffort(&model.Model), core.GetModelVariant(&model.Model)), model.UseFor})
		}
	}
	if note, err = c.FormatChatSystemMessage(payload); err != nil {
		return "", "", err
	}
	identity = noNote
	if len(settings.AgentModels) > 0 {
		identity = uuid.NewSHA1(uuid.NameSpaceOID, []byte(note)).String()
	}
	return note, identity, nil
}

// knownNote is the identity of the list a Provider instance was last told in a Chat,
// which messages keep in a field of theirs, or noNote.
func (s *SQLiteStorage) knownNote(ctx context.Context, thread, instance, field string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := noNote
	err := s.conn.QueryRowContext(ctx, `SELECT json_extract(m.snapshot_json,'$.'||?3) FROM chat_messages m
		WHERE m.thread_id=?1 AND json_extract(m.snapshot_json,'$.'||?3)<>'' AND json_extract(m.snapshot_json,'$.acceptedProviderId')=?2
		AND NOT EXISTS(SELECT 1 FROM chat_activities a WHERE a.thread_id=?1 AND json_extract(a.snapshot_json,'$.kind')='compaction'
			AND json_extract(a.snapshot_json,'$.ordinal')>json_extract(m.snapshot_json,'$.ordinal'))
		ORDER BY json_extract(m.snapshot_json,'$.ordinal') DESC LIMIT 1`, thread, instance, field).Scan(&known)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return known, err
}

// agentUnavailable says why an agent can take no work now, or is empty.
func (entry ProviderSelectionEntry) agentUnavailable() string {
	switch {
	case !entry.Enabled:
		return "turned off in Hearth's settings"
	case entry.Snapshot == nil || entry.Snapshot.Status == "checking":
		return "still being checked"
	case !entry.Snapshot.Installed:
		return "not installed"
	case entry.Snapshot.Status == "unauthenticated":
		return "not signed in"
	case entry.Snapshot.Status != "ready":
		return "not ready: " + entry.Snapshot.Status
	}
	return ""
}

func (entry ProviderSelectionEntry) agentName() string {
	if entry.Snapshot != nil && entry.Snapshot.DisplayName != "" {
		return entry.Snapshot.DisplayName
	}
	return entry.InstanceID
}

// model finds one of an agent's models by the ID or name an agent gave.
func (entry ProviderSelectionEntry) model(name string) *c.ProviderModel {
	if entry.Snapshot == nil {
		return nil
	}
	for _, matches := range []func(c.ProviderModel) bool{
		func(m c.ProviderModel) bool { return m.ID == name },
		func(m c.ProviderModel) bool { return strings.EqualFold(m.Name, name) },
		// Claude Code's own short names, such as "opus" for "Opus 5.6".
		func(m c.ProviderModel) bool {
			return strings.EqualFold(strings.TrimRight(m.Name, " .0123456789"), name)
		},
	} {
		if i := slices.IndexFunc(entry.Snapshot.Models, func(m c.ProviderModel) bool { return m.Availability != "unavailable" && matches(m) }); i >= 0 {
			return &entry.Snapshot.Models[i]
		}
	}
	return nil
}

// defaultModel is the model an agent works with when none is named.
func (entry ProviderSelectionEntry) defaultModel() *c.ProviderModel {
	var first *c.ProviderModel
	for i := range entry.Snapshot.Models {
		model := &entry.Snapshot.Models[i]
		if model.Availability == "unavailable" {
			continue
		}
		if model.IsDefault {
			return model
		}
		first = cmp.Or(first, model)
	}
	return first
}

// agentSelection resolves what create_agent was asked for. Without a choice the
// child works with the parent's own selection. It never replaces a choice that
// is unavailable: the caller must know that another model would do the work.
func (view ProviderSelectionView) agentSelection(parent c.ModelSelection, settings *c.ProviderApplicationSettings, agent, model, effort string) (c.ModelSelection, error) {
	var none c.ModelSelection
	if agent == "" && model == "" && effort == "" {
		return parent, nil
	}
	var entry *ProviderSelectionEntry
	switch {
	case agent != "":
		if entry = view.find(agent); entry == nil {
			if i := slices.IndexFunc(view, func(e ProviderSelectionEntry) bool { return strings.EqualFold(e.agentName(), agent) }); i >= 0 {
				entry = &view[i]
			}
		}
		if entry == nil {
			return none, fmt.Errorf("There is no agent %q. Call list_agent_models for the agents and models that exist", agent)
		}
	case model == "":
		entry = view.find(parent.InstanceID)
	default:
		// A model alone names its agent, the parent's own first.
		if entry = view.find(parent.InstanceID); entry == nil || entry.model(model) == nil {
			var offering []string
			for i := range view {
				if view[i].agentUnavailable() == "" && view[i].model(model) != nil {
					entry, offering = &view[i], append(offering, view[i].InstanceID)
				}
			}
			switch len(offering) {
			case 0:
				return none, fmt.Errorf("No available agent offers the model %q. Call list_agent_models for the models that exist", model)
			case 1:
			default:
				return none, fmt.Errorf("Several agents offer the model %q: %s. Pass one of them as agent", model, strings.Join(offering, ", "))
			}
		}
	}
	if entry == nil {
		return none, errors.New("The agent of this chat is unavailable")
	}
	if reason := entry.agentUnavailable(); reason != "" {
		return none, fmt.Errorf("%s can't work now: %s", entry.agentName(), reason)
	}
	var chosen *c.ProviderModel
	switch {
	case model != "":
		if chosen = entry.model(model); chosen == nil {
			return none, fmt.Errorf("%s has no available model %q. Call list_agent_models for its models", entry.agentName(), model)
		}
	case entry.InstanceID == parent.InstanceID:
		chosen = entry.model(parent.Model)
	case settings.DefaultChatModel != nil && settings.DefaultChatModel.InstanceID == entry.InstanceID:
		chosen = entry.model(settings.DefaultChatModel.Model)
	}
	if chosen = cmp.Or(chosen, entry.defaultModel()); chosen == nil {
		return none, fmt.Errorf("%s offers no model now", entry.agentName())
	}
	selection := c.ModelSelection{InstanceID: entry.InstanceID, Model: chosen.ID}
	effortOption, efforts := core.EffortLevels(chosen)
	// The user's own settings for this model bring its other options along.
	sources := []c.ModelSelection{parent}
	for _, listed := range settings.AgentModels {
		sources = append(sources, listed.Model)
	}
	if settings.DefaultChatModel != nil {
		sources = append(sources, *settings.DefaultChatModel)
	}
	for _, source := range sources {
		if source.InstanceID == selection.InstanceID && source.Model == selection.Model && (effort == "" || source.Options[effortOption] == effort) {
			selection.Options = maps.Clone(source.Options)
			break
		}
	}
	if effort != "" {
		if !slices.Contains(efforts, effort) {
			if len(efforts) == 0 {
				return none, fmt.Errorf("The model %s takes no effort", chosen.ID)
			}
			return none, fmt.Errorf("The model %s takes the efforts %s", chosen.ID, strings.Join(efforts, ", "))
		}
		if selection.Options == nil {
			selection.Options = map[string]any{}
		}
		selection.Options[effortOption] = effort
	}
	return core.NormalizeModelSelection(selection, *chosen), nil
}

// runtimeModeLevels orders the permission modes of all Providers by how much an
// agent may do without asking: 1 asks before every change, 2 changes files of
// the Worktree, 3 lets the Provider judge what is safe, 4 never asks.
var runtimeModeLevels = map[string]int{
	"claude-default": 1, "claude-accept-edits": 2, "claude-auto": 3, "claude-bypass": 4,
	"codex-default": 2, "codex-auto-review": 3, "codex-full-access": 4,
	"antigravity-default": 1, "antigravity-accept-edits": 2, "antigravity-auto": 3,
	"grok-default": 1, "grok-auto": 3, "grok-always-approve": 4,
}

// agentPermission is what a child may do without asking.
type agentPermission struct {
	mode string
	auto bool
	// fits tells that the child may do no more than its parent. Otherwise mode is
	// the strictest the child's agent has, and the user must agree to it first.
	fits bool
}

// childPermission carries a Chat's permission over to a child, which may work
// for another agent. Agents name and grade their modes differently, so the child
// gets the highest mode that is not above the parent's.
func childPermission(parent c.ChatThread, from, to *c.ProviderSnapshot) agentPermission {
	var modes []string
	if to.RuntimeModes != nil {
		modes = *to.RuntimeModes
	}
	auto := to.SupportsAutoAcceptPermissions != nil && *to.SupportsAutoAcceptPermissions
	if from != nil && from.Kind == to.Kind && (len(modes) == 0 || slices.Contains(modes, parent.RuntimeMode)) {
		return agentPermission{parent.RuntimeMode, auto && parent.AutoAcceptPermissions, true}
	}
	limit := runtimeModeLevels[parent.RuntimeMode]
	if limit == 0 {
		// OpenCode and Pi follow rules of their own, which compare to no mode.
		// Only the strictest mode is surely no wider than those.
		limit = 1
		if from != nil && from.Kind == "codex" {
			limit = 2 // What Codex does without a mode chosen.
		} else if parent.AutoAcceptPermissions {
			limit = 3
		}
	}
	best, strictest := "", ""
	for _, mode := range modes {
		level := runtimeModeLevels[mode]
		if level == 0 {
			continue
		}
		if level <= limit && level > runtimeModeLevels[best] {
			best = mode
		}
		if strictest == "" || level < runtimeModeLevels[strictest] {
			strictest = mode
		}
	}
	switch {
	case best != "":
		return agentPermission{best, false, true}
	case limit == 4:
		return agentPermission{"provider-default", auto, true}
	case strictest != "":
		return agentPermission{strictest, false, false}
	}
	return agentPermission{"provider-default", false, false}
}

// runningChatConfiguration is a Chat with the selection and permission its
// running Turn started with, which may differ from what is chosen for the next.
func runningChatConfiguration(thread c.ChatThread) (c.ChatThread, error) {
	if thread.Status != "running" || len(thread.TurnConfiguration) == 0 || string(thread.TurnConfiguration) == "null" {
		return thread, nil
	}
	thread.ModelOptions = nil // Decoding adds to a map that is there.
	err := json.Unmarshal(thread.TurnConfiguration, &thread)
	return thread, err
}

// agentChoice is who create_agent was asked to give a task to. All empty is the
// agent of the Chat itself.
type agentChoice struct{ agent, model, effort, profile string }

// profileSelection finds a role and what it works with. Nothing takes the place
// of a role that can't work: the user chose its model.
func (view ProviderSelectionView) profileSelection(settings *c.ProviderApplicationSettings, choice agentChoice) (c.ModelSelection, *c.AgentProfile, error) {
	var none c.ModelSelection
	if choice.agent != "" || choice.model != "" || choice.effort != "" {
		return none, nil, errors.New("A profile brings its own agent, model and effort. Pass only the profile")
	}
	role := settings.FindAgentProfile(choice.profile)
	if role == nil {
		return none, nil, fmt.Errorf("The user has no role %q. Call list_agent_models for the roles that exist", choice.profile)
	}
	selection, err := view.agentSelection(role.Model, settings, role.Model.InstanceID, role.Model.Model, "")
	if err != nil {
		return none, nil, fmt.Errorf("The role %q can't work now. Tell the user why, and don't give its work to another agent unless they agree: %w", role.Name, err)
	}
	return selection, &c.AgentProfile{Name: role.Name, Avatar: role.Avatar, Instructions: role.Instructions}, nil
}

// requestAgent creates the child an agent asked for with create_agent. It asks
// the user first when the child could do more than this Chat may, once per Chat
// and agent. An agent on the user's own list of models, or one a message of the
// Chat asks for, needs no question.
func (s *ChatService) requestAgent(ctx context.Context, parent string, choice agentChoice, title, prompt, workspace string) (any, error) {
	if workspace != "" && workspace != "shared" && workspace != "worktree" {
		return nil, fmt.Errorf("workspace is worktree or shared, not %q", workspace)
	}
	snapshot, err := s.storage.ReadChatSnapshot(parent, 1, nil)
	if err != nil {
		return nil, err
	}
	thread, err := runningChatConfiguration(snapshot.Thread)
	if err != nil {
		return nil, err
	}
	if thread.ProviderInstanceID == nil || thread.ModelID == nil || s.registry == nil {
		return nil, errors.New("This chat has no agent and model yet")
	}
	view, err := s.registry.Capture()
	if err != nil {
		return nil, err
	}
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	parentModel := c.ModelSelection{InstanceID: *thread.ProviderInstanceID, Model: *thread.ModelID, Options: thread.ModelOptions}
	var selection c.ModelSelection
	var profile *c.AgentProfile
	if choice.profile != "" {
		selection, profile, err = view.profileSelection(settings, choice)
	} else {
		selection, err = view.agentSelection(parentModel, settings, choice.agent, choice.model, choice.effort)
	}
	if err != nil {
		return nil, err
	}
	request := chatAgentRequest{ParentThreadID: parent, Title: title, Prompt: prompt, Profile: profile, ProviderInstanceID: &selection.InstanceID, ModelID: &selection.Model, ModelOptions: selection.Options}
	target := view.find(selection.InstanceID)
	var from *c.ProviderSnapshot
	if entry := view.find(parentModel.InstanceID); entry != nil {
		from = entry.Snapshot
	}
	if target != nil && target.Snapshot != nil {
		permission := childPermission(thread, from, target.Snapshot)
		request.Confirmed = permission.fits || slices.ContainsFunc(settings.AgentModels, func(m c.AgentModel) bool { return m.Model.InstanceID == selection.InstanceID })
		if !request.Confirmed {
			if request.Confirmed, err = s.storage.chatAsksForAgent(ctx, parent, selection.InstanceID); err != nil {
				return nil, err
			}
		}
		if !request.Confirmed {
			if request.Confirmed, err = s.confirmAgent(ctx, parent, target, title, prompt, permission.mode); err != nil {
				return nil, err
			}
		}
	}
	var own *createdAgentWorkspace
	if workspace == "worktree" {
		worktree, described, err := s.createAgentWorktree(ctx, thread, title)
		if err != nil {
			return nil, err
		}
		own, request.WorktreeID = described, worktree.ID
	}
	params, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	created, err := s.handleAgent(ctx, c.Request{ID: uuid.NewString(), Method: "chat.agents.create", Params: params})
	if own == nil {
		return created, err
	}
	if err != nil {
		// Nothing has worked in the new Worktree.
		if failure := s.removeAgentWorktree(context.WithoutCancel(ctx), request.WorktreeID, own.Branch); failure != nil {
			log.Printf("Agent worktree: %v", failure)
		}
		return nil, err
	}
	return createdAgent{ChatAgent: created.(c.ChatAgent), Workspace: own}, nil
}

// chatAsksForAgent reports whether the user picked an agent with @ in a message
// of the Chat. Taking that message back takes this permission back as well.
func (s *SQLiteStorage) chatAsksForAgent(ctx context.Context, thread, instance string) (asks bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_messages m, json_each(m.snapshot_json,'$.document.contexts') r
		WHERE m.thread_id=? AND json_extract(m.snapshot_json,'$.role')='user'
		AND json_extract(r.value,'$.kind')=? AND json_extract(r.value,'$.providerInstanceId')=?)`, thread, c.ChatContextAgent, instance).Scan(&asks)
	return asks, err
}

// confirmAgent asks in the Chat whether an agent whose permissions don't match
// the Chat's may work for it. The answered question is the record of a yes.
func (s *ChatService) confirmAgent(ctx context.Context, parent string, target *ProviderSelectionEntry, title, prompt, mode string) (bool, error) {
	var agreed bool
	s.storage.mu.Lock()
	err := s.storage.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.kind')='approval'
		AND json_extract(snapshot_json,'$.payload.agentRequest.instanceId')=? AND json_extract(snapshot_json,'$.payload.agentRequest.runtimeMode')=? AND json_extract(snapshot_json,'$.payload.decision')='accept')`,
		parent, target.InstanceID, mode).Scan(&agreed)
	s.storage.mu.Unlock()
	if err != nil || agreed {
		return agreed, err
	}
	s.mu.Lock()
	execution := s.live[parent]
	s.mu.Unlock()
	name := target.agentName()
	if execution != nil {
		allowed, _ := s.askInChat(ctx, parent, execution, map[string]any{
			"message": fmt.Sprintf("Let %s work on “%s”? This chat's permission doesn't carry over to it.", name, title), "command": prompt,
			"agentRequest": map[string]string{"instanceId": target.InstanceID, "kind": target.Snapshot.Kind, "name": name, "title": title, "runtimeMode": mode},
		})
		if allowed {
			return true, nil
		}
	}
	return false, fmt.Errorf("The user did not agree to let %s work for this chat. Don't ask again for this task: do it yourself, or tell the user what is missing", name)
}

// agentModelCatalog is the answer to list_agent_models.
type agentModelCatalog struct {
	Agents []agentModelAgent `json:"agents"`
	// Suited repeats the user's own list, in the words of the settings.
	Suited []agentModelSuited `json:"suited,omitempty"`
}

type agentModelAgent struct {
	Agent       string             `json:"agent"`
	Name        string             `json:"name"`
	Current     bool               `json:"current,omitempty"`
	Unavailable string             `json:"unavailable,omitempty"`
	Models      []agentModelOption `json:"models"`
	More        int                `json:"more,omitempty"`
}

type agentModelOption struct {
	Model   string   `json:"model"`
	Name    string   `json:"name,omitempty"`
	Default bool     `json:"default,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
}

type agentModelSuited struct {
	Profile string `json:"profile,omitempty"`
	Agent   string `json:"agent"`
	Model   string `json:"model"`
	Suits   string `json:"suits,omitempty"`
}

// agentModelListLimit is how many models of one agent an answer names. OpenCode
// can offer hundreds.
const agentModelListLimit = 20

// listAgentModels names the agents and models create_agent takes. query keeps
// the models whose ID or name holds it.
func (s *ChatService) listAgentModels(parent, query string) (*agentModelCatalog, error) {
	if s.registry == nil {
		return nil, errors.New("No agents are available")
	}
	view, err := s.registry.Capture()
	if err != nil {
		return nil, err
	}
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	snapshot, err := s.storage.ReadChatSnapshot(parent, 1, nil)
	if err != nil {
		return nil, err
	}
	thread, err := runningChatConfiguration(snapshot.Thread)
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	result := &agentModelCatalog{Agents: []agentModelAgent{}}
	for _, entry := range view {
		agent := agentModelAgent{Agent: entry.InstanceID, Name: entry.agentName(), Unavailable: entry.agentUnavailable(), Models: []agentModelOption{},
			Current: thread.ProviderInstanceID != nil && *thread.ProviderInstanceID == entry.InstanceID}
		if entry.Snapshot != nil && agent.Unavailable == "" {
			for _, model := range entry.Snapshot.Models {
				if model.Availability == "unavailable" || !strings.Contains(strings.ToLower(model.ID+"\n"+model.Name), query) {
					continue
				}
				if len(agent.Models) == agentModelListLimit {
					agent.More++
					continue
				}
				_, efforts := core.EffortLevels(&model)
				option := agentModelOption{Model: model.ID, Default: model.IsDefault, Efforts: efforts}
				if model.Name != model.ID {
					option.Name = model.Name
				}
				agent.Models = append(agent.Models, option)
			}
		}
		result.Agents = append(result.Agents, agent)
	}
	for _, model := range settings.AgentModels {
		result.Suited = append(result.Suited, agentModelSuited{model.Name, model.Model.InstanceID, model.Model.Model, model.UseFor})
	}
	return result, nil
}
