package runtime

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// hearthmateSkillRequests adds the role "mate" to a fixture and serves its Skills.
func hearthmateSkillRequests(t *testing.T, service *ChatService, storage *SQLiteStorage, home string) (folder string, call func(method string, in c.HearthmateSkillsRequest) (any, error)) {
	t.Helper()
	storage.providers.folders = newHearthmateFolders(filepath.Join(home, ".hearth"))
	folder = storage.providers.folders.skills("mate")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	service.skills.changed = func() {}
	return folder, func(method string, in c.HearthmateSkillsRequest) (any, error) {
		in.ID = "mate"
		raw, _ := json.Marshal(in)
		return service.skills.HandleHearthmate(context.Background(), c.Request{Method: method, Params: raw})
	}
}

func TestHearthmateSkillLinks(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]string{
		"a/b":                                  "github a/b ",
		"github.com/a/b":                       "github a/b ",
		"https://github.com/a/b.git":           "github a/b ",
		"https://github.com/a/b/tree/main/x/y": "github a/b main/x/y",
		"https://github.com/a/b/blob/v1/x/SKILL.md":                        "github a/b v1/x",
		"https://github.com/a/b/issues":                                    "github a/b ",
		"https://raw.githubusercontent.com/a/b/main/x/SKILL.md":            "github a/b main/x",
		"https://raw.githubusercontent.com/a/b/refs/heads/main/x/SKILL.md": "github a/b main/x",
		"https://gitlab.com/g/sub/b/-/tree/main/x?ref_type=heads":          "git https://gitlab.com/g/sub/b main/x",
		"https://gitee.com/a/b/tree/master/x":                              "git https://gitee.com/a/b master/x",
		"https://codeberg.org/a/b/src/branch/main/x":                       "git https://codeberg.org/a/b main/x",
		"git@git.example.com:team/b.git":                                   "git git@git.example.com:team/b.git ",
		"ssh://git@git.example.com:22/b.git":                               "git ssh://git@git.example.com:22/b.git ",
		"https://example.com/docs/SKILL.md":                                "file https://example.com/docs/SKILL.md",
		// Git would run a program, read this computer or show a password.
		"ext::sh -c x": "", "file:///etc": "", "http://github.com/a/b": "", "--upload-pack=x/y": "",
		"https://user:secret@example.com/a": "", "ssh://-oProxyCommand=x/a": "", "-x@host:a": "", "": "", "a": "",
	} {
		source, ok := parseSkillLink(link)
		got := ""
		if ok && source.file != "" {
			got = "file " + source.file
		} else if ok {
			got = source.entry.SourceType + " " + source.entry.Source + " " + strings.Join(source.rest, "/")
		}
		if got != want {
			t.Errorf("%q is read as %q, want %q", link, got, want)
		}
	}
}

// Skills come from a repository, a folder, another agent's or are written by the user.
// They are copies in the role's folder, whose changes leave the original alone, and
// what the user did not agree to replace stays.
func TestHearthmateSkillFiles(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	service, storage, off, env := disabledSkillFixture(t)
	skillCatalogRequests(t, service, storage)
	home := env["HOME"]
	folder, call := hearthmateSkillRequests(t, service, storage, home)
	origin := filepath.Join(home, "origin", "a", "b.git")
	git, write, read := skillUpdateOrigin(t, service, origin)
	list := func(method string, in c.HearthmateSkillsRequest) map[string]c.HearthmateSkill {
		t.Helper()
		result, err := call(method, in)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		skills := map[string]c.HearthmateSkill{}
		for _, skill := range result.(c.HearthmateSkills).Skills {
			skills[skill.Folder] = skill
		}
		return skills
	}
	find := func(source string) map[string]c.HearthmateSkillCandidate {
		t.Helper()
		result, err := call(c.HearthmateSkillsFindMethod, c.HearthmateSkillsRequest{Source: source})
		if err != nil {
			t.Fatalf("find in %s: %v", source, err)
		}
		found := map[string]c.HearthmateSkillCandidate{}
		for _, item := range result.(c.HearthmateSkillCandidates).Skills {
			found[item.Name] = item
		}
		return found
	}

	write(filepath.Join(origin, "skills", "one", "SKILL.md"), "---\nname: One Skill\ndescription: first\n---\none\n")
	write(filepath.Join(origin, "skills", "one", "scripts", "run.sh"), "echo\n")
	write(filepath.Join(origin, "skills", "one", "examples", "SKILL.md"), "---\nname: inside\n---\n")
	write(filepath.Join(origin, ".claude", "skills", "one", "SKILL.md"), "---\nname: One Skill\ndescription: copy\n---\n")
	write(filepath.Join(origin, "skills", "zwei", "SKILL.md"), "---\nname: 第二\n---\ntwo\n")
	git("add", "-A")
	git("commit", "-q", "-m", "x")
	git("branch", "feature/new")

	found := find("a/b")
	if one := found["One Skill"]; len(found) != 2 || one.Path != "skills/one" || !one.Scripts || one.Exists || found["第二"].Scripts {
		t.Fatalf("found %+v", found)
	}
	// The name of a branch can hold a slash.
	link := "https://github.com/a/b/tree/feature/new/skills/one"
	found = find(link)
	if len(found) != 1 || found["One Skill"].Path != "skills/one" {
		t.Fatalf("found by link %+v", found)
	}
	skills := list(c.HearthmateSkillsAddMethod, c.HearthmateSkillsRequest{Source: link, Skills: []c.HearthmateSkillCandidate{found["One Skill"]}})
	if one := skills["one-skill"]; len(skills) != 1 || one.Name != "One Skill" || one.Source == nil || one.Source.Repository != "a/b" {
		t.Fatalf("added %+v", skills)
	}
	if read(filepath.Join(folder, "one-skill", "scripts", "run.sh")) != "echo\n" {
		t.Fatal("a file is missing")
	}
	record := readSkillSources(filepath.Join(filepath.Dir(folder), hearthmateSkillsRecord))["one-skill"]
	if record.Ref != "feature/new" || record.SkillPath != "skills/one/SKILL.md" || record.SkillFolderHash != git("rev-parse", "HEAD:skills/one") || record.SourceURL != "https://github.com/a/b.git" {
		t.Fatalf("recorded %+v", record)
	}
	// It is there now, and the user has not agreed to replace it.
	if _, err := call(c.HearthmateSkillsAddMethod, c.HearthmateSkillsRequest{Source: link, Skills: []c.HearthmateSkillCandidate{found["One Skill"]}}); err == nil {
		t.Fatal("a Skill was replaced unasked")
	}
	if !find("a/b")["One Skill"].Exists {
		t.Fatal("the existing Skill is not named")
	}

	git("checkout", "-q", "feature/new")
	write(filepath.Join(origin, "skills", "one", "SKILL.md"), "---\nname: One Skill\n---\nnewer\n")
	git("commit", "-q", "-a", "-m", "y")
	checked := list(c.HearthmateSkillsCheckMethod, c.HearthmateSkillsRequest{Force: true})["one-skill"]
	if checked.Update == nil || checked.Update.Status != "available" || len(checked.Update.Modified) != 0 {
		t.Fatalf("update %+v", checked.Update)
	}
	updated := list(c.HearthmateSkillsUpdateMethod, c.HearthmateSkillsRequest{Folder: "one-skill", Update: *checked.Update})["one-skill"]
	if updated.Update == nil || updated.Update.Status != "current" || !strings.Contains(read(filepath.Join(folder, "one-skill", "SKILL.md")), "newer") {
		t.Fatalf("after the update %+v", updated.Update)
	}

	// Copies of Skills that the agents have stand for themselves.
	installed := find(c.HearthmateSkillsInstalled)
	list(c.HearthmateSkillsAddMethod, c.HearthmateSkillsRequest{Source: c.HearthmateSkillsInstalled, Skills: []c.HearthmateSkillCandidate{installed["off-skill"]}})
	previous := read(off)
	if _, err := call(c.HearthmateSkillsWriteMethod, c.HearthmateSkillsRequest{Folder: "off-skill", Text: &c.HearthmateSkillText{Markdown: "x", Previous: "older"}}); err == nil {
		t.Fatal("a change from elsewhere was lost")
	}
	edited := strings.Replace(previous, "description: off", "description: mine", 1)
	skills = list(c.HearthmateSkillsWriteMethod, c.HearthmateSkillsRequest{Folder: "off-skill", Text: &c.HearthmateSkillText{Markdown: edited, Previous: previous}})
	if skills["off-skill"].Description != "mine" || skills["off-skill"].Source != nil || read(off) != previous {
		t.Fatalf("after editing the copy %+v", skills)
	}

	// The text field adds lines without the line endings of the file.
	windows := strings.ReplaceAll(edited, "\n", "\r\n")
	write(filepath.Join(folder, "off-skill", "SKILL.md"), windows)
	list(c.HearthmateSkillsWriteMethod, c.HearthmateSkillsRequest{Folder: "off-skill", Text: &c.HearthmateSkillText{Markdown: windows + "more\n", Previous: windows}})
	if read(filepath.Join(folder, "off-skill", "SKILL.md")) != windows+"more\r\n" {
		t.Fatal("the line endings of a file are mixed")
	}

	// A folder is copied without what its links lead to outside.
	local := filepath.Join(home, "mine")
	write(filepath.Join(local, "SKILL.md"), "---\nname: mine\n---\n")
	write(filepath.Join(home, "secret"), "secret")
	linked := os.Symlink(filepath.Join(home, "secret"), filepath.Join(local, "notes.md")) == nil
	found = find(local)
	list(c.HearthmateSkillsAddMethod, c.HearthmateSkillsRequest{Source: local, Skills: []c.HearthmateSkillCandidate{found["mine"]}})
	if _, err := os.Lstat(filepath.Join(folder, "mine", "notes.md")); linked && err == nil {
		t.Fatal("a file from outside the folder was copied")
	}

	skills = list(c.HearthmateSkillsWriteMethod, c.HearthmateSkillsRequest{Text: &c.HearthmateSkillText{Name: "周报: 一", Description: "a: \"b\"\nc", Instructions: "Do it."}})
	if own := skills["周报-一"]; own.Name != "周报-一" || own.Description != `a: "b" c` {
		t.Fatalf("written %+v", skills)
	}
	if _, err := call(c.HearthmateSkillsWriteMethod, c.HearthmateSkillsRequest{Text: &c.HearthmateSkillText{Name: "周报 一"}}); err == nil {
		t.Fatal("a new Skill replaced another")
	}
	write(filepath.Join(folder, "broken", "note.md"), "x")
	if skills = list(c.HearthmateSkillsListMethod, c.HearthmateSkillsRequest{}); !skills["broken"].Unreadable || len(skills) != 5 {
		t.Fatalf("listed %+v", skills)
	}

	// The record of a removed Skill must not come back with another of its name.
	if _, err := call(c.HearthmateSkillsForgetMethod, c.HearthmateSkillsRequest{Folder: "one-skill"}); err == nil {
		t.Fatal("forgot a Skill that is there")
	}
	if err := os.RemoveAll(filepath.Join(folder, "one-skill")); err != nil {
		t.Fatal(err)
	}
	list(c.HearthmateSkillsForgetMethod, c.HearthmateSkillsRequest{Folder: "one-skill"})
	if sources := readSkillSources(filepath.Join(filepath.Dir(folder), hearthmateSkillsRecord)); len(sources) != 0 {
		t.Fatalf("still recorded %+v", sources)
	}
	for _, outside := range []string{"..", "../mate", ".agents", "a/b", `a\b`} {
		if _, err := call(c.HearthmateSkillsReadMethod, c.HearthmateSkillsRequest{Folder: outside}); err == nil {
			t.Fatalf("read %q", outside)
		}
	}
}

// Only an agent that works as the role learns of its Skills, and then they replace
// others of the same name. Nothing is written to the agents' own folders.
func TestHearthmateSkillsApplyToProviderLaunch(t *testing.T) {
	t.Parallel()
	service, storage, off, env := disabledSkillFixture(t)
	home := env["HOME"]
	folder, _ := hearthmateSkillRequests(t, service, storage, home)
	mine, kept := filepath.Join(folder, "kept-skill"), filepath.Join(filepath.Dir(filepath.Dir(off)), "kept-skill")
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("---\nname: kept-skill\ndescription: of the mate\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := folderFiles(t, home, folder)
	for _, kind := range []string{"claude", "codex", "opencode", "antigravity", "grok", "pi"} {
		told := map[string]string{}
		for _, mate := range []string{"", "mate"} {
			launchEnv := map[string]string{}
			for name, value := range env {
				launchEnv[name] = value
			}
			launch := mcpLaunch{cleanup: func() {}}
			if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, Hearthmate: mate}, home, launchEnv, &launch); err != nil {
				t.Fatal(kind, err)
			}
			text := strings.Join(slices.Concat(launch.arguments, launch.rules, launch.codex, []string{launchEnv["OPENCODE_CONFIG_CONTENT"]}), "\n")
			for _, argument := range launch.arguments {
				if filepath.Ext(argument) == ".mjs" {
					raw, _ := os.ReadFile(argument)
					text += string(raw)
				}
			}
			launch.cleanup()
			told[mate] = text
		}
		want := map[string]string{
			"claude": filepath.Join(filepath.Dir(folder), hearthmateClaudeFolder), "codex": skillPath(filepath.Join(kept, "SKILL.md")),
			"opencode": mine, "antigravity": folder, "grok": "of the mate", "pi": mine,
		}[kind]
		if text := told["mate"]; !strings.Contains(strings.ReplaceAll(text, `\\`, `\`), want) {
			t.Errorf("%s of the role is told\n%s\nwithout %s", kind, text, want)
		}
		if text := told[""]; kind != "codex" && (strings.Contains(strings.ReplaceAll(text, `\\`, `\`), folder) || strings.Contains(text, hearthmateClaudeFolder)) {
			t.Errorf("another %s is told\n%s", kind, text)
		}
		if kind == "claude" && (!strings.Contains(told["mate"], `"kept-skill":"off"`) || strings.Contains(told[""], `"kept-skill":"off"`)) {
			t.Errorf("Claude offers both Skills of one name: %s", told["mate"])
		}
	}
	if after := folderFiles(t, home, folder); !slices.Equal(before, after) {
		t.Errorf("files before %q\nafter %q", before, after)
	}
	// The message box offers the role's own in place of the other.
	for mate, want := range map[string]string{"": "kept", "mate": "of the mate"} {
		found, _ := service.skills.composerSkills(t.Context(), c.ProviderInstanceConfig{Kind: "antigravity", InstanceID: "antigravity", Hearthmate: mate}, home, env)
		var offered []string
		for _, skill := range found {
			if skill.name == "kept-skill" {
				offered = append(offered, skill.description)
			}
		}
		if !slices.Contains(offered, want) || mate != "" && len(offered) != 1 {
			t.Errorf("the message box of %q offers %q", mate, offered)
		}
	}
	// A process that runs already has the Skills from its start.
	revision := service.skills.launchRevision("mate")
	if revision == service.skills.launchRevision("") {
		t.Error("the role would share a process with others")
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("---\nname: kept-skill\ndescription: changed now\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if service.skills.launchRevision("mate") == revision {
		t.Error("a changed Skill would wait for a new process")
	}
}

// folderFiles lists the files of the agents under home.
func folderFiles(t *testing.T, home, except string) []string {
	t.Helper()
	var files []string
	for _, folder := range []string{".agents", ".claude", ".codex", ".config", ".gemini", ".grok", ".pi", ".opencode"} {
		_ = filepath.WalkDir(filepath.Join(home, folder), func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && !strings.HasPrefix(path, except) {
				files = append(files, path)
			}
			return nil
		})
	}
	return files
}

// Agents that can't load the role's Skills, or may not describe them, are told of them,
// and all learn that they can change. Side chats and other Chats are not.
func TestHearthmateSkillsInContext(t *testing.T) {
	t.Parallel()
	service, storage, _, env := disabledSkillFixture(t)
	service.storage = storage
	folder, _ := hearthmateSkillRequests(t, service, storage, env["HOME"])
	for name, more := range map[string]string{"open": "", "asked": "\ndisable-model-invocation: true"} {
		if err := os.MkdirAll(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name, "SKILL.md"), []byte("---\nname: mate-"+name+"\ndescription: <b>"+more+"\n---\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	thread := c.ChatThread{ID: "chat", Profile: &c.AgentProfile{ID: "mate", Name: "Mate"}}
	told := func(kind string, thread c.ChatThread) string {
		t.Helper()
		config := c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, Hearthmate: service.skills.hearthmateOf(thread)}
		text, err := service.skillContext(t.Context(), config, env, thread, env["HOME"])
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	side := thread
	side.CreatedBy, side.ParentThreadID = c.ChatCreatedBySide, &thread.ID
	gone := thread
	gone.Profile = &c.AgentProfile{ID: "gone", Name: "Gone"}
	for _, other := range []c.ChatThread{{ID: "chat"}, side, gone} {
		if text := told("grok", other); strings.Contains(text, "mate-") {
			t.Errorf("a Chat that is not the role's is told %s", text)
		}
	}
	text := told("grok", thread)
	if before, after, ok := strings.Cut(text, "only when the user asks"); !ok || !strings.Contains(before, "mate-open") || !strings.Contains(after, "mate-asked") || strings.Contains(text, "<b>") {
		t.Errorf("Grok is told %s", text)
	}

	// Codex may keep the descriptions of its own list from the model.
	if text := told("codex", thread); !strings.Contains(text, "mate-open") || !strings.Contains(text, "&lt;b&gt;") {
		t.Errorf("Codex is told %s", text)
	}
	// Any file of a Skill can change what the agent knows of it.
	before := map[string]string{}
	for _, kind := range []string{"claude", "codex", "grok", "opencode", "pi", "antigravity"} {
		if before[kind] = told(kind, thread); before[kind] == "" {
			t.Errorf("%s is not told to read a changed Skill again", kind)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "open", "more.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for kind, text := range before {
		// The others take new instructions only with a new process, and go by none of it.
		now, keeps := told(kind, thread), slices.Contains(keepsInstructions, kind)
		if (now != text) != keeps {
			t.Errorf("%s learns of a change: %v", kind, !keeps)
		}
		if changed := changedSkills(contextIdentity(text), contextIdentity(now)); keeps != slices.Equal(changed, []string{"mate-open"}) {
			t.Errorf("%s is told that %q changed", kind, changed)
		}
	}
}
