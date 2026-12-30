package contracts

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ScriptCreateInput retains commands as data; discovery and creation never run them.
type ScriptCreateInput struct {
	ProjectID        string `json:"projectId"`
	Name             string `json:"name"`
	Command          string `json:"command"`
	WorkingDirectory string `json:"workingDirectory,omitempty"`
	// BindingID names the Project's folder that the command runs in. Without
	// it, the command runs in any.
	BindingID string `json:"bindingId,omitempty"`
}

// ScriptUpdateInput replaces a saved command's name, command line and
// working directory; its Project does not change.
type ScriptUpdateInput struct {
	ID string `json:"id"`
	ScriptCreateInput
}

type ScriptDefinition struct {
	ID               string `json:"id"`
	ProjectID        string `json:"projectId"`
	Name             string `json:"name"`
	Command          string `json:"command"`
	WorkingDirectory string `json:"workingDirectory"`
	BindingID        string `json:"bindingId,omitempty"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}
type ScriptCreateManyInput struct {
	ProjectID string              `json:"projectId"`
	Items     []ScriptCreateInput `json:"items"`
}
type ScriptCreateManyResult struct {
	Created []ScriptDefinition `json:"created"`
	Skipped int                `json:"skipped"`
}
type ScriptDiscoveryAlternative struct {
	Label   string `json:"label"`
	Command string `json:"command"`
}
type ScriptDiscoveryCandidate struct {
	ID               string                       `json:"id"`
	Name             string                       `json:"name"`
	Command          string                       `json:"command"`
	WorkingDirectory string                       `json:"workingDirectory"`
	Ecosystem        string                       `json:"ecosystem"`
	Sources          []string                     `json:"sources"`
	Kind             string                       `json:"kind"`
	Notes            []string                     `json:"notes"`
	NeedsInput       bool                         `json:"needsInput"`
	Alternatives     []ScriptDiscoveryAlternative `json:"alternatives,omitempty"`
}
type ScriptDiscoveryDiagnostic struct {
	Path string `json:"path"`
	Code string `json:"code"`
}
type ScriptDiscoverResult struct {
	Candidates  []ScriptDiscoveryCandidate  `json:"candidates"`
	Diagnostics []ScriptDiscoveryDiagnostic `json:"diagnostics"`
	Truncated   bool                        `json:"truncated"`
}

// NormalizeScriptWorkingDirectory matches the portable Worktree-relative contract.
func NormalizeScriptWorkingDirectory(value string) (string, error) {
	if len([]rune(value)) > 1024 || strings.HasPrefix(value, "/") || strings.HasPrefix(value, `\`) || len(value) >= 2 && ((value[0] >= 'a' && value[0] <= 'z') || (value[0] >= 'A' && value[0] <= 'Z')) && value[1] == ':' {
		return "", fmt.Errorf("working directory must stay inside the Worktree")
	}
	for _, r := range value {
		if r < 32 || r == 127 {
			return "", fmt.Errorf("invalid working directory")
		}
	}
	var parts []string
	for _, part := range strings.Split(strings.ReplaceAll(value, `\`, "/"), "/") {
		if part == ".." {
			return "", fmt.Errorf("working directory must stay inside the Worktree")
		}
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ".", nil
	}
	return strings.Join(parts, "/"), nil
}
func ParseScriptCreateInput(data []byte) (*ScriptCreateInput, error) {
	o := readSchemaObject(data)
	value := &ScriptCreateInput{ProjectID: o.text("projectId", 1, -1), Name: o.text("name", 1, -1), Command: o.text("command", 1, -1)}
	if utf8.RuneCountInString(value.Name) > 80 {
		o.fail("name", "command name exceeds 80 characters")
	}
	if utf8.RuneCountInString(value.Command) > 4000 {
		o.fail("command", "command exceeds 4000 characters")
	}
	if _, ok := o.fields["workingDirectory"]; ok {
		value.WorkingDirectory = o.text("workingDirectory", 0, 1024)
	}
	if _, ok := o.fields["bindingId"]; ok {
		value.BindingID = o.text("bindingId", 1, 256)
	}
	directory, err := NormalizeScriptWorkingDirectory(value.WorkingDirectory)
	o.accept("workingDirectory", err)
	value.WorkingDirectory = directory
	return value, o.err
}
func ParseScriptCreateManyInput(data []byte) (*ScriptCreateManyInput, error) {
	o := readSchemaObject(data)
	result := &ScriptCreateManyInput{ProjectID: o.text("projectId", 1, -1)}
	var items []json.RawMessage
	if err := json.Unmarshal(o.fields["items"], &items); err != nil {
		return nil, err
	}
	if len(items) < 1 || len(items) > 1000 {
		return nil, fmt.Errorf("select between 1 and 1000 commands")
	}
	for _, raw := range items {
		item := readSchemaObject(raw)
		if item.err != nil {
			return nil, item.err
		}
		item.fields["projectId"], _ = json.Marshal(result.ProjectID)
		merged, _ := json.Marshal(item.fields)
		parsed, err := ParseScriptCreateInput(merged)
		if err != nil {
			return nil, err
		}
		result.Items = append(result.Items, *parsed)
	}
	return result, o.err
}
