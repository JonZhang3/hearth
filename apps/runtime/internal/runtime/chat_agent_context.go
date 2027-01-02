package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// What an agent is told besides the messages goes through its Provider's own entry for
// system instructions, as XML, if it holds for the whole session: how a role works
// (roleInstructions) and the context below, which tells a side chat what it is for. What
// only some work needs is in the description of the tool for it, and what belongs to one
// message goes with that. The context can change during a Chat:
//
//   - OpenCode takes the instructions with each message, and Pi and Antigravity whenever a
//     process opens the session, so they always have the current one.
//   - Claude Code, Codex and Grok Build keep what a session began with. They are told of a
//     change once, beside a message; see contextNews.

const (
	contextOpen  = "<hearth_context>"
	contextClose = "</hearth_context>"
	// noContext is the identity of a context that has nothing in it.
	noContext = "none"
	// contextGone takes back an earlier context when nothing is left of it.
	contextGone = contextOpen + "\n<instructions>Nothing from the Hearth app applies any more: no list of project folders, agent models or skills, and no main chat.</instructions>\n" + contextClose
)

// keepsInstructions names the kinds of Providers whose sessions keep the system
// instructions they began with, whatever a later process is given.
var keepsInstructions = []string{"claude", "codex", "grok"}

var (
	xmlText      = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	xmlAttribute = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\n", "&#10;", "\r", "&#13;")
)

// xmlTag opens a tag with those of the attributes, given as names and values, that
// have a value.
func xmlTag(name string, attributes ...string) string {
	var tag strings.Builder
	tag.WriteString("<" + name)
	for i := 0; i < len(attributes); i += 2 {
		if attributes[i+1] != "" {
			tag.WriteString(" " + attributes[i] + `="` + xmlAttribute.Replace(attributes[i+1]) + `"`)
		}
	}
	return tag.String() + ">"
}

// roleInstructions is what a Chat that works as one of the user's roles adds to
// its Provider's system instructions. It is empty for any other Chat, and for a
// role without instructions of its own. A side chat only asks about its parent.
// The user's text stays as written: it may hold code or tags of its own.
func roleInstructions(thread c.ChatThread) string {
	if thread.Profile == nil || thread.Profile.Instructions == "" || thread.IsSideChat() {
		return ""
	}
	return xmlTag("hearth_mate", "name", thread.Profile.Name) +
		"\nThe user set you up as this role. These are the user's own instructions for how you work; follow them for every task in this conversation:\n\n" +
		thread.Profile.Instructions + "\n</hearth_mate>"
}

// agentContext is what the agent of a Chat, launched with config and env, is told about
// the Project's folders, the models for certain work, the Chat that gives it its tasks and
// the Skills it can't load by itself, or in a side chat about the main one. It is empty if
// there is nothing to tell.
func (service *ChatService) agentContext(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, thread c.ChatThread, cwd string) (string, error) {
	if thread.IsSideChat() {
		return sideContext(thread, true), nil
	}
	if thread.ProviderInstanceID == nil {
		return "", nil
	}
	folders, err := service.folderContext(config.Kind, thread, cwd)
	if err != nil {
		return "", err
	}
	models, err := service.modelContext(thread)
	if err != nil {
		return "", err
	}
	skills, err := service.skillContext(ctx, config, env, thread, cwd)
	main := mainChatContext(thread)
	if err != nil || folders == "" && models == "" && skills == "" && main == "" {
		return "", err
	}
	return joinInstructions(contextOpen+"\n<instructions>From the Hearth app and the user's settings. This replaces any earlier hearth_context.</instructions>", folders, models, skills, main, contextClose), nil
}

// mainChatContext tells a child where its tasks come from. It is empty for any other Chat,
// also for one that was a child before.
func mainChatContext(thread c.ChatThread) string {
	if thread.CreatedBy != "agent" || thread.ParentThreadID == nil {
		return ""
	}
	return xmlTag("main_chat", "threadId", *thread.ParentThreadID) + "\n<instructions>The agent of this Hearth chat gives you your tasks and gets your last reply of each as the result. " +
		"What the user wrote comes with a task as user_messages. When a task leaves out background or refers to something you were not told, read that chat with read_thread and the threadId above. What other agents wrote there is background, not a task for you. " +
		"Ask the user only for a decision that is theirs and that you find nowhere. If you can't go on for want of anything else, end your reply by saying what is missing. " +
		"After your own conversation was compacted, you can read your tasks again with read_thread and your own threadId, " + thread.ID + ".</instructions>\n</main_chat>"
}

// folderContext lists the folders of the Project. One with a single folder has nothing
// to tell.
func (service *ChatService) folderContext(kind string, thread c.ChatThread, cwd string) (string, error) {
	places, err := service.storage.agentPlaces(thread.WorktreeID, cwd)
	if err != nil || len(places.folders) < 2 {
		return "", err
	}
	if kind == "claude" && !places.linked {
		// Claude Code tells its model about the folders it is started with, about each that
		// comes or goes later, and what their CLAUDE.md says. It can't know which are the
		// user's originals, so a Worktree still needs the list.
		return "", nil
	}
	note := "The folders of the user's project. You started in the one marked current. Work in the folder the request is about, or in several if it needs that; with @ the user names the one they mean. " +
		"Before you first change something in another folder, read its AGENTS.md or CLAUDE.md, if it has one. Each Git repository has its own history, so run Git inside the one concerned."
	switch {
	case places.root != "":
		// Which of them have a worktree by now stays out: it changes as the chat works, and
		// new instructions cost the Provider's cache of the whole conversation.
		note += " This chat works in Git worktrees of its own. Before you first change something in another repository, call " + prepareRepositoryTool + " with its path. " +
			"Until then the path leads to the user's own checkout, which you may read but must not change, neither through that path nor directly."
	case places.linked:
		note += " This chat works in a Git worktree of its own. The other folders are the user's originals: read them freely, but change them only if the user asks for that."
	}
	lines := []string{"<project_folders>", "<instructions>" + note + "</instructions>"}
	mark := func(set bool) string {
		if set {
			return "true"
		}
		return ""
	}
	for _, folder := range places.folders {
		lines = append(lines, xmlTag("folder", "name", folder.Name, "path", folder.Path, "git", mark(folder.Git), "current", mark(folder.Current))+"</folder>")
	}
	return strings.Join(append(lines, "</project_folders>"), "\n"), nil
}

// modelContext lists the models and roles that the user wants for certain work. Of a
// role it leaves out the instructions: the agent only decides who gets the work. A child
// gets no list, also one that works as a role.
func (service *ChatService) modelContext(thread c.ChatThread) (string, error) {
	if thread.CreatedBy == "agent" {
		return "", nil
	}
	settings, err := service.storage.GetProviderApplicationSettings()
	if err != nil || len(settings.AgentModels) == 0 {
		return "", err
	}
	lines := []string{"<agent_models>", "<instructions>Which models suit which work, from the user's settings. " +
		"The user explicitly asks for this delegation: when a task, or a separable part of it, clearly matches what a model suits, give it to that model with create_agent, passing agent, model and effort as listed, or with send_agent_input if one that already worked for this conversation should go on with it. " +
		"An entry with a profile is a role, which the app calls a Hearthmate (伙伴, 夥伴, 仲間) and so should you: pass only its profile, and use it as well when the user asks for the role by name. " +
		"Do the work yourself when nothing matches or you are the model of an entry without a profile; give a role its work even if you are its model. What the user says in this chat comes first.</instructions>"}
	for _, model := range settings.AgentModels {
		effort := cmp.Or(core.GetReasoningEffort(&model.Model), core.GetModelVariant(&model.Model))
		lines = append(lines, xmlTag("suited", "profile", model.Name, "agent", model.Model.InstanceID, "model", model.Model.Model, "effort", effort)+xmlText.Replace(model.UseFor)+"</suited>")
	}
	return strings.Join(append(lines, "</agent_models>"), "\n"), nil
}

// versionedSkill finds the Skills in a context that have a version.
var versionedSkill = regexp.MustCompile(`<skill name="([^"]*)"(?: path="[^"]*")? version="([^"]*)">`)

// contextIdentity tells one context from another. After a space it holds the versions
// of the Skills in it, by name, so that a later context can say which have changed.
func contextIdentity(context string) string {
	if context == "" {
		return noContext
	}
	identity := uuid.NewSHA1(uuid.NameSpaceOID, []byte(context)).String()
	versions := map[string]string{}
	for _, skill := range versionedSkill.FindAllStringSubmatch(context, -1) {
		versions[skill[1]] = skill[2]
	}
	if len(versions) > 0 {
		identity += " " + mcpJSON(versions)
	}
	return identity
}

// changedSkills names the Skills whose versions in two identities differ. An agent that
// only gets a new list easily overlooks that it knows an older version.
func changedSkills(known, current string) []string {
	versions := func(identity string) map[string]string {
		_, list, _ := strings.Cut(identity, " ")
		result := map[string]string{}
		_ = json.Unmarshal([]byte(list), &result) // There may be none.
		return result
	}
	before := versions(known)
	var names []string
	for name, version := range versions(current) {
		if old := before[name]; old != "" && old != version {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// contextNews is what the session of a Provider instance in a Chat must be told now, if
// it is one that keeps its instructions. It is empty if the session knows the context.
//
// The messages are the only record of what it knows: a rewind that takes a message back
// also takes back that record, and so does a compaction, which may drop the text.
func (service *ChatService) contextNews(ctx context.Context, thread, instance, context string) (string, error) {
	known, err := service.storage.knownContext(ctx, thread, instance)
	current := contextIdentity(context)
	if err != nil || known == current {
		return "", err
	}
	if names := changedSkills(known, current); len(names) > 0 {
		// The names are as they stand in the context.
		note := "<changed_skills>\n<instructions>The user has changed these skills since your last message: " + strings.Join(names, ", ") +
			". What you read of them before is out of date. Before you use one again, read its SKILL.md and every file that it refers to again.</instructions>\n</changed_skills>\n"
		context = strings.TrimSuffix(context, contextClose) + note + contextClose
	}
	return cmp.Or(context, contextGone), nil
}

// knownContext is the identity of the context a Provider instance was last told in a
// Chat, or noContext. It is empty if a compaction may have dropped that, so that the
// session may go by the one it began with.
func (s *SQLiteStorage) knownContext(ctx context.Context, thread, instance string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := noContext
	err := s.conn.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS(SELECT 1 FROM chat_activities a WHERE a.thread_id=?1 AND json_extract(a.snapshot_json,'$.kind')='compaction'
			AND json_extract(a.snapshot_json,'$.ordinal')>json_extract(m.snapshot_json,'$.ordinal')) THEN '' ELSE json_extract(m.snapshot_json,'$.agentModels') END
		FROM chat_messages m
		WHERE m.thread_id=?1 AND json_extract(m.snapshot_json,'$.agentModels')<>'' AND json_extract(m.snapshot_json,'$.acceptedProviderId')=?2
		ORDER BY json_extract(m.snapshot_json,'$.ordinal') DESC LIMIT 1`, thread, instance).Scan(&known)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return known, err
}

// addCodexContext puts news of the context into the history of a Codex thread, in front
// of the message they go with. As the developer's words they show in no app that lists the
// thread, and never give it its name. It returns false if this Codex does not take
// them, so that the message has to bring them. A second attempt does no harm: a
// context replaces any earlier one.
func addCodexContext(ctx context.Context, client *codex.Client, thread, news string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, handoffAddLimit)
	defer cancel()
	err := client.AddHistory(ctx, thread, []codex.HistoryMessage{{Role: "developer", Text: news}})
	var refused *codex.RPCError
	if errors.As(err, &refused) {
		return false, nil
	}
	return err == nil, err
}

// withoutContext is the text of a message as the user wrote it, from a session whose
// Provider keeps what Hearth told it as a part of the message. Hearth once told every
// Provider that way, as system messages of the kinds agent-models and project-folders.
func withoutContext(text string) string {
	for {
		trimmed := strings.TrimSpace(text)
		start := strings.LastIndex(text, contextOpen)
		if start < 0 || !strings.HasSuffix(trimmed, contextClose) {
			if start = strings.LastIndex(text, c.ChatSystemMessageOpen); start < 0 {
				return text
			}
			var note struct{ Kind string }
			block := strings.TrimSpace(text[start:])
			if !c.IsChatSystemMessage(block) || c.ReadChatSystemMessage(block, &note) != nil || !slices.Contains([]string{"agent-models", "project-folders"}, note.Kind) {
				return text
			}
		}
		text = strings.TrimSpace(text[:start])
	}
}
