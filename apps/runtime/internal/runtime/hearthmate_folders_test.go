package runtime

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// avatarPNG is an uploaded picture of one color.
func avatarPNG(t *testing.T, shade uint8) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, c.AgentAvatarSize, c.AgentAvatarSize))
	picture.Set(0, 0, color.Gray{Y: shade})
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Roles of earlier releases move from config.toml to folders once, with nothing
// lost, and the Chats that know only their names still find them after a rename. An
// interrupted move is finished without a second copy.
func TestHearthmatesMoveToFolders(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	config := filepath.Join(root, "config.toml")
	picture, err := NewAgentAvatars(root).save(avatarPNG(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	original := `# mine
[chat]
prompt_suggestions = false
agent_models = [
  { provider = "claude", model = "small", use_for = "tests" },
  { name = "审查员", avatar = "stone", provider = "codex", model = "big", options = { effort = "high" }, use_for = "reviews", instructions = "Only report.\n\nDon't change code.\n" },
  { name = "Ada", avatar = "` + picture.ID + `", provider = "pi", model = "m" },
]
`
	if err := os.WriteFile(config, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newProviderSettingsStore(config, root)
	if err := store.migrateHearthmates(); err != nil {
		t.Fatal(err)
	}
	moved := store.Settings()
	if len(moved.AgentModels) != 3 || moved.ConfigError != "" {
		t.Fatalf("after the move: %+v", moved)
	}
	reviewer, ada, unnamed := moved.AgentModels[0], moved.AgentModels[1], moved.AgentModels[2]
	if reviewer.ID == "" || reviewer.Name != "审查员" || reviewer.Instructions != "Only report.\n\nDon't change code." || reviewer.Model.Options["effort"] != "high" ||
		ada.Name != "Ada" || ada.Avatar != picture.ID || unnamed.ID != "" || unnamed.UseFor != "tests" {
		t.Fatalf("the move changed the list: %+v", moved.AgentModels)
	}
	raw, _ := os.ReadFile(config)
	if strings.Contains(string(raw), "Ada") || !strings.Contains(string(raw), "# mine") || !strings.Contains(string(raw), "tests") {
		t.Fatalf("config.toml after the move:\n%s", raw)
	}
	if backup, err := os.ReadFile(filepath.Join(root, "config.before-hearthmates.toml")); err != nil || string(backup) != original {
		t.Fatal("no copy of the original file", err)
	}

	// The process ended before the roles were taken out of config.toml.
	if err := os.WriteFile(config, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	store = newProviderSettingsStore(config, root)
	if err := store.migrateHearthmates(); err != nil {
		t.Fatal(err)
	}
	if again := store.Settings(); !reflect.DeepEqual(again.AgentModels, moved.AgentModels) {
		t.Fatalf("the second move changed the list: %+v", again.AgentModels)
	}

	next := store.Settings()
	next.AgentModels[1].Name, next.AgentModels[1].Avatar = "Grace", "cat"
	if _, err := store.SaveSettings(next); err != nil {
		t.Fatal(err)
	}
	owners, err := NewAgentAvatars(root).owners()
	if err != nil || c.CurrentAgentAvatar(owners, "", "Ada", "old") != "cat" || c.CurrentAgentAvatar(owners, "", "stranger", "old") != "old" {
		t.Fatalf("an earlier Chat lost its role: %+v %v", owners, err)
	}
	if _, err := os.Stat(filepath.Join(root, "hearthmates", ada.ID, "avatar.png")); !os.IsNotExist(err) {
		t.Fatal("the replaced picture still counts", err)
	}
}

// Users edit, copy and break the folders by hand. Each stands for itself, and a role
// that goes leaves its last picture for the Chats.
func TestHearthmateFoldersStandAlone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := newProviderSettingsStore(filepath.Join(root, "config.toml"), root)
	changes := 0
	store.SetHearthmatesChanged(func() { changes++ })
	model := c.ModelSelection{InstanceID: "codex", Model: "big"}
	settings := store.Settings()
	settings.AgentModels = []c.AgentModel{{Model: model, Name: "Ada", Avatar: "cat"}, {Model: model, Name: "Grace", Instructions: "Be brief."}}
	saved, err := store.SaveSettings(settings)
	if err != nil || len(saved.AgentModels) != 2 || changes != 1 {
		t.Fatal(saved, changes, err)
	}
	ada, grace := saved.AgentModels[0], saved.AgentModels[1]
	folder := func(parts ...string) string { return filepath.Join(append([]string{root, "hearthmates"}, parts...)...) }
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refresh := func() c.ProviderApplicationSettings {
		t.Helper()
		if _, err := store.Refresh(); err != nil {
			t.Fatal(err)
		}
		return store.Settings()
	}

	profile, err := os.ReadFile(folder(ada.ID, "profile.toml"))
	if err != nil {
		t.Fatal(err)
	}
	write(folder(ada.ID, "profile.toml"), append([]byte("# my helper\n"), profile...))
	write(folder(ada.ID, "instructions.md"), []byte("\ufeffRead first.\r\nThen write.\r\n"))
	write(folder(ada.ID, "avatar.png"), avatarPNG(t, 2))
	edited := refresh().AgentModels[0]
	if edited.Instructions != "Read first.\nThen write." || !c.UploadedAgentAvatar(edited.Avatar) || changes != 2 {
		t.Fatalf("edits by hand: %+v, %d changes", edited, changes)
	}

	// A copy of the folder is another role, which needs a name of its own.
	if err := os.CopyFS(folder(ada.ID+" copy"), os.DirFS(folder(ada.ID))); err != nil {
		t.Fatal(err)
	}
	if got := refresh(); len(got.AgentModels) != 2 || got.AgentModels[0].ID != ada.ID || !strings.Contains(got.ConfigError, "Ada") {
		t.Fatalf("two roles of one name: %+v", got)
	}
	write(folder(ada.ID+" copy", "profile.toml"), bytes.Replace(profile, []byte("Ada"), []byte("Eve"), 1))
	if got := refresh(); len(got.AgentModels) != 3 || got.ConfigError != "" {
		t.Fatalf("the renamed copy: %+v", got)
	}

	// A broken folder is reported and stays as it is while the others are saved.
	broken := []byte("nmae = \"Grace\"\n")
	write(folder(grace.ID, "profile.toml"), broken)
	next := refresh()
	if len(next.AgentModels) != 2 || !strings.Contains(next.ConfigError, "nmae") {
		t.Fatalf("a broken folder: %+v", next)
	}
	sent, _ := json.Marshal(next)
	if received, err := c.ParseProviderApplicationSettings(sent); err != nil || received.ConfigError != next.ConfigError {
		t.Fatal("the desktop doesn't learn why a role is missing", err)
	}
	next.AgentModels = next.AgentModels[:1]
	next.AgentModels[0].UseFor = "drafts"
	saved, err = store.SaveSettings(next)
	if err != nil || len(saved.AgentModels) != 1 || saved.AgentModels[0].UseFor != "drafts" {
		t.Fatal(saved, err)
	}
	if raw, _ := os.ReadFile(folder(grace.ID, "profile.toml")); !bytes.Equal(raw, broken) {
		t.Fatalf("saving changed the broken folder: %s", raw)
	}
	if raw, _ := os.ReadFile(folder(ada.ID, "profile.toml")); !bytes.HasPrefix(raw, []byte("# my helper\n")) {
		t.Fatalf("saving dropped a comment: %s", raw)
	}
	if _, err := os.Stat(folder(".deleted", ada.ID+" copy", "instructions.md")); err != nil {
		t.Fatal("the removed role is gone for good", err)
	}

	if err := os.RemoveAll(folder(ada.ID)); err != nil {
		t.Fatal(err)
	}
	if got := refresh(); len(got.AgentModels) != 0 {
		t.Fatalf("the folder is gone: %+v", got.AgentModels)
	}
	avatars := NewAgentAvatars(root)
	owners, err := avatars.owners()
	if last := c.CurrentAgentAvatar(owners, ada.ID, "Ada", "cat"); err != nil || last != edited.Avatar {
		t.Fatal("Chats lost the last picture", last, err)
	}
	if _, err := avatars.read(edited.Avatar); err != nil {
		t.Fatal(err)
	}
}
