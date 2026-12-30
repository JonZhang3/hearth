package contracts

import (
	"encoding/json"
	"regexp"
	"strings"
)

type ExecutionHost struct {
	Kind                string  `json:"kind"`
	ConnectionProfileID *string `json:"connectionProfileId,omitempty"`
}
type ProjectIconPreference struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
}
type ProjectAutomaticIcon struct {
	Source   string `json:"source"`
	MIMEType string `json:"mimeType"`
	Revision string `json:"revision"`
}
type Project struct {
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	RootPath       string                `json:"rootPath"`
	VCS            string                `json:"vcs"`
	IconPreference ProjectIconPreference `json:"iconPreference"`
	AutomaticIcon  *ProjectAutomaticIcon `json:"automaticIcon"`
	CreatedAt      string                `json:"createdAt"`
	UpdatedAt      string                `json:"updatedAt"`
}
type Worktree struct {
	ID             string  `json:"id"`
	ProjectID      string  `json:"projectId"`
	BindingID      *string `json:"bindingId,omitempty"`
	Path           string  `json:"path"`
	Branch         *string `json:"branch"`
	Head           *string `json:"head"`
	IsMainWorktree bool    `json:"isMainWorktree"`
	Availability   string  `json:"availability"`
	// The outer pointer distinguishes omitted legacy data from explicit null.
	DisplayName **string `json:"displayName,omitempty"`
	// OwnerWorktreeID is set in a Worktree that has a folder of its own, beside
	// whose checkout the other repositories of the Project get theirs: to its own
	// ID for the checkout that Chats start in, to that one's for each other.
	OwnerWorktreeID *string `json:"ownerWorktreeId,omitempty"`
}

// Beside tells whether this is a further repository of another Worktree, which
// is not one to choose by itself.
func (w Worktree) Beside() bool { return w.OwnerWorktreeID != nil && *w.OwnerWorktreeID != w.ID }

// Shared tells whether the other repositories of the Project can have a checkout
// in this Worktree.
func (w Worktree) Shared() bool { return w.OwnerWorktreeID != nil && *w.OwnerWorktreeID == w.ID }

type ProjectHostBinding struct {
	ID              string        `json:"id"`
	ProjectID       string        `json:"projectId"`
	Host            ExecutionHost `json:"host"`
	RootPath        string        `json:"rootPath"`
	WorkRootPath    *string       `json:"workRootPath"`
	VCS             string        `json:"vcs"`
	State           string        `json:"state"`
	PathFlavor      string        `json:"pathFlavor"`
	RemoteProjectID *string       `json:"remoteProjectId,omitempty"`
	Label           *string       `json:"label,omitempty"`
	CreatedAt       string        `json:"createdAt"`
	UpdatedAt       string        `json:"updatedAt"`
}
type ProjectWithWorktrees struct {
	Project      Project               `json:"project"`
	Worktrees    []Worktree            `json:"worktrees"`
	HostBindings *[]ProjectHostBinding `json:"hostBindings,omitempty"`
}

// ParseExecutionHost validates explicit local or SSH request ownership.
func ParseExecutionHost(data []byte) (ExecutionHost, error) { return parseExecutionHost(data) }

func parseExecutionHost(data []byte) (ExecutionHost, error) {
	o := readSchemaObject(data)
	host := ExecutionHost{Kind: o.oneOf("kind", "local", "ssh")}
	if host.Kind == "ssh" {
		id := o.text("connectionProfileId", 1, -1)
		host.ConnectionProfileID = &id
	}
	return host, o.err
}

var projectIconNames = []string{"folder", "money", "book", "education", "edit", "design", "code", "terminal", "music", "entertainment", "brush", "palette", "health", "settings", "flower", "briefcase", "analytics", "award", "fitness", "notebook", "legal", "global", "travel", "tools", "pet", "science", "brain", "favorite", "plant", "package", "rocket", "camera", "coffee", "game", "idea", "security", "database", "cloud", "home", "shopping"}
var iconRevision = regexp.MustCompile(`^[0-9a-f]{64}$`)

func parseProjectIcon(data []byte) (ProjectIconPreference, error) {
	o := readSchemaObject(data)
	icon := ProjectIconPreference{Kind: o.oneOf("kind", "automatic", "emoji", "icon")}
	switch icon.Kind {
	case "emoji":
		icon.Value = o.text("value", 1, 64)
		if strings.ContainsFunc(icon.Value, func(r rune) bool { return r <= 31 || r == 127 }) {
			o.fail("value", "Emoji contains control characters.")
		}
	case "icon":
		icon.Name = o.oneOf("name", projectIconNames...)
		icon.Color = o.oneOf("color", "neutral", "red", "orange", "amber", "green", "blue", "violet", "pink")
	}
	return icon, o.err
}
func parseAutomaticIcon(data []byte) (*ProjectAutomaticIcon, error) {
	o := readSchemaObject(data)
	icon := &ProjectAutomaticIcon{Source: o.oneOf("source", "local", "github"), MIMEType: o.oneOf("mimeType", "image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml", "image/x-icon"), Revision: o.text("revision", 0, -1)}
	if !iconRevision.MatchString(icon.Revision) {
		o.fail("revision", "expected SHA-256 revision")
	}
	return icon, o.err
}
func ParseProject(data []byte) (*Project, error) {
	o := readSchemaObject(data)
	o.defaultValue("iconPreference", `{"kind":"automatic"}`)
	o.defaultValue("automaticIcon", "null")
	project := &Project{ID: o.text("id", 1, -1), Name: o.text("name", 1, -1), RootPath: o.text("rootPath", 1, -1), VCS: o.oneOf("vcs", "git", "none"), CreatedAt: o.dateTime("createdAt"), UpdatedAt: o.dateTime("updatedAt")}
	icon, err := parseProjectIcon(o.fields["iconPreference"])
	o.accept("iconPreference", err)
	project.IconPreference = icon
	if !o.isNull("automaticIcon") {
		icon, err := parseAutomaticIcon(o.fields["automaticIcon"])
		o.accept("automaticIcon", err)
		project.AutomaticIcon = icon
	}
	if o.err != nil {
		return nil, o.err
	}
	return project, nil
}
func ParseWorktree(data []byte) (*Worktree, error) {
	o := readSchemaObject(data)
	worktree := &Worktree{ID: o.text("id", 1, -1), ProjectID: o.text("projectId", 1, -1), BindingID: o.optionalText("bindingId", 1, 256), Path: o.text("path", 1, -1), Branch: o.nullableText("branch", 1, -1), Head: o.nullableText("head", 1, -1), IsMainWorktree: o.boolean("isMainWorktree"), Availability: o.oneOf("availability", "available", "unavailable", "removed")}
	if _, exists := o.fields["displayName"]; exists {
		var value *string
		if !o.isNull("displayName") {
			name := trimSchemaURL(o.text("displayName", 0, -1))
			raw, _ := json.Marshal(name)
			check := &schemaObject{fields: map[string]json.RawMessage{"name": raw}}
			name = check.text("name", 1, 160)
			o.accept("displayName", check.err)
			value = &name
		}
		worktree.DisplayName = &value
	}
	if !o.isNull("ownerWorktreeId") {
		worktree.OwnerWorktreeID = o.optionalText("ownerWorktreeId", 1, -1)
	}
	if o.err != nil {
		return nil, o.err
	}
	return worktree, nil
}
func ParseProjectHostBinding(data []byte) (*ProjectHostBinding, error) {
	o := readSchemaObject(data)
	binding := &ProjectHostBinding{ID: o.text("id", 1, 256), ProjectID: o.text("projectId", 1, -1), RootPath: o.text("rootPath", 1, 4096), WorkRootPath: o.nullableText("workRootPath", 1, 4096), VCS: o.oneOf("vcs", "git", "none"), State: o.oneOf("state", "ready", "setting-up", "error"), PathFlavor: o.oneOf("pathFlavor", "posix", "win32"), RemoteProjectID: o.optionalText("remoteProjectId", 1, -1), Label: o.optionalText("label", 1, 4096), CreatedAt: o.dateTime("createdAt"), UpdatedAt: o.dateTime("updatedAt")}
	host, err := parseExecutionHost(o.fields["host"])
	o.accept("host", err)
	binding.Host = host
	if o.err != nil {
		return nil, o.err
	}
	return binding, nil
}
func ParseProjectWithWorktrees(data []byte) (*ProjectWithWorktrees, error) {
	o := readSchemaObject(data)
	value := &ProjectWithWorktrees{Worktrees: []Worktree{}}
	project, err := ParseProject(o.fields["project"])
	o.accept("project", err)
	if project != nil {
		value.Project = *project
	}
	for i, raw := range o.array("worktrees", 0, -1) {
		worktree, err := ParseWorktree(raw)
		o.acceptIndex("worktrees", i, err)
		if worktree != nil {
			value.Worktrees = append(value.Worktrees, *worktree)
		}
	}
	if _, exists := o.fields["hostBindings"]; exists {
		bindings := []ProjectHostBinding{}
		for i, raw := range o.array("hostBindings", 0, -1) {
			binding, err := ParseProjectHostBinding(raw)
			o.acceptIndex("hostBindings", i, err)
			if binding != nil {
				bindings = append(bindings, *binding)
			}
		}
		value.HostBindings = &bindings
	}
	if o.err != nil {
		return nil, o.err
	}
	return value, nil
}
func (p *ProjectWithWorktrees) UnmarshalJSON(data []byte) error {
	value, err := ParseProjectWithWorktrees(data)
	if err != nil {
		return err
	}
	*p = *value
	return nil
}

// ParseProjectList validates every nested entry before publishing any list update.
func ParseProjectList(data []byte) ([]ProjectWithWorktrees, error) {
	o := &schemaObject{fields: map[string]json.RawMessage{"projects": data}}
	projects := []ProjectWithWorktrees{}
	for i, raw := range o.array("projects", 0, -1) {
		project, err := ParseProjectWithWorktrees(raw)
		o.acceptIndex("projects", i, err)
		if project != nil {
			projects = append(projects, *project)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	return projects, nil
}

// ParseProjectListInput applies the original empty-object request schema.
func ParseProjectListInput(data []byte) error { return readSchemaObject(data).err }

type ProjectIconImage struct {
	MIMEType string `json:"mimeType"`
	Data     []byte `json:"data"`
}
