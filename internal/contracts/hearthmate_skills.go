package contracts

import (
	"cmp"
	"strings"
	"unicode"
)

// The methods for the Skills that belong to one role. Each takes a
// HearthmateSkillsRequest, and answers with a HearthmateSkills unless it says
// otherwise. Only the computer that has the role may use them.
const (
	HearthmateSkillsListMethod = "hearthmate.skills.list"
	// HearthmateSkillsFindMethod answers with the HearthmateSkillCandidates of a source.
	HearthmateSkillsFindMethod = "hearthmate.skills.find"
	// HearthmateSkillsAddMethod copies candidates to the role.
	HearthmateSkillsAddMethod = "hearthmate.skills.add"
	// HearthmateSkillsReadMethod answers with a HearthmateSkillText.
	HearthmateSkillsReadMethod = "hearthmate.skills.read"
	// HearthmateSkillsWriteMethod saves a SKILL.md, in a new folder if none is named.
	HearthmateSkillsWriteMethod = "hearthmate.skills.write"
	// HearthmateSkillsForgetMethod clears what is recorded of a Skill whose folder
	// the desktop moved to the trash.
	HearthmateSkillsForgetMethod = "hearthmate.skills.forget"
	HearthmateSkillsCheckMethod  = "hearthmate.skills.check"
	HearthmateSkillsUpdateMethod = "hearthmate.skills.update"
)

// HearthmateSkillsInstalled is the source that stands for the Skills that the
// user's agents already have. Others are a link or the path of a folder.
const HearthmateSkillsInstalled = "installed"

// HearthmateSkillsRequest is what the methods take. ID is that of the role, and
// Folder the name of a Skill's folder there.
type HearthmateSkillsRequest struct {
	ID     string `json:"id"`
	Folder string `json:"folder,omitempty"`
	// Source and Skills say what to find and to add.
	Source string                     `json:"source,omitempty"`
	Skills []HearthmateSkillCandidate `json:"skills,omitempty"`
	// Text is the SKILL.md to write, or the parts of a new one.
	Text *HearthmateSkillText `json:"text,omitempty"`
	// Update is the state that the user saw and agreed to.
	Update SkillUpdate `json:"update,omitzero"`
	// Force checks for updates again, also after a recent check.
	Force bool `json:"force,omitempty"`
}

// HearthmateSkills lists the Skills of a role.
type HearthmateSkills struct {
	// Directory holds a folder for each Skill.
	Directory string            `json:"directory"`
	Skills    []HearthmateSkill `json:"skills"`
}

// HearthmateSkill is one Skill of a role.
type HearthmateSkill struct {
	Folder      string `json:"folder"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Unreadable marks a folder without a SKILL.md that agents can load.
	Unreadable bool `json:"unreadable,omitempty"`
	// Source and Update are set for a Skill from a Git repository.
	Source *SkillSource `json:"source,omitempty"`
	Update *SkillUpdate `json:"update,omitempty"`
}

// HearthmateSkillCandidate is a Skill found in a source.
type HearthmateSkillCandidate struct {
	// Path is where the source has it.
	Path        string `json:"path"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Scripts tells that it brings programs the agent may run.
	Scripts bool `json:"scripts,omitempty"`
	// Incomplete tells that it refers to files that a link to SKILL.md alone
	// does not bring.
	Incomplete bool `json:"incomplete,omitempty"`
	// Exists tells that the role has a Skill in the same folder, which adding
	// this one replaces.
	Exists bool `json:"exists,omitempty"`
}

// HearthmateSkillCandidates are the Skills in a source.
type HearthmateSkillCandidates struct {
	Skills []HearthmateSkillCandidate `json:"skills"`
}

// HearthmateSkillText is a SKILL.md: its Markdown, or the parts of a new one.
type HearthmateSkillText struct {
	Markdown string `json:"markdown,omitempty"`
	// Previous is the Markdown that the user began to edit.
	Previous string `json:"previous,omitempty"`

	Name         string `json:"name,omitempty"`
	Description  string `json:"description,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

// SkillFolderName makes the name of a folder from that of a Skill. Unlike the
// skills CLI it keeps the letters of every language.
func SkillFolderName(name string) string {
	name = strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && r != '-' && r != '_' && r != '.'
	}), "-")
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64])
	}
	return cmp.Or(strings.Trim(name, "-."), "skill")
}
