package app

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

type ScriptDiscoveryDraft struct {
	Candidate c.ScriptDiscoveryCandidate
	Reviewed  bool
}

// ScriptDiscovery owns transient edits and selection; scans never save commands.
type ScriptDiscovery struct {
	WorktreeID                                string
	Result                                    *c.ScriptDiscoverResult
	Drafts                                    map[string]*ScriptDiscoveryDraft
	Selected                                  map[string]bool
	selectionOrder                            []string
	Saved                                     []c.ScriptDefinition
	Expanded, Query, Ecosystem, Status, Error string
	Loading                                   bool
	generation                                uint64
	completedWorktree                         string
}

func (s *ScriptDiscovery) Begin(worktreeID string) uint64 {
	s.generation++
	if s.completedWorktree != worktreeID {
		// Another Worktree's results stay on screen, inert, until this scan
		// replaces them, so the dialog keeps its height. Nothing chosen there
		// carries over.
		s.Selected = map[string]bool{}
		s.selectionOrder = nil
		s.Expanded = ""
		s.completedWorktree = ""
	}
	s.WorktreeID = worktreeID
	s.Loading = true
	s.Error = ""
	if s.Ecosystem == "" {
		s.Ecosystem = "all"
	}
	if s.Status == "" {
		s.Status = "all"
	}
	return s.generation
}
func (s *ScriptDiscovery) Cancel() { s.generation++; s.Loading = false }

// Complete rejects late scans and keeps edits only when their source fingerprint is unchanged.
func (s *ScriptDiscovery) Complete(generation uint64, result *c.ScriptDiscoverResult, err error) bool {
	if generation != s.generation {
		return false
	}
	s.Loading = false
	// Results kept from another Worktree must not stay selectable here.
	if (err != nil || result == nil) && s.completedWorktree != s.WorktreeID {
		s.Result, s.Drafts = nil, map[string]*ScriptDiscoveryDraft{}
	}
	if err != nil {
		s.Error = err.Error()
		return true
	}
	if result == nil {
		return true
	}
	previous := map[string]c.ScriptDiscoveryCandidate{}
	if s.completedWorktree == s.WorktreeID && s.Result != nil {
		for _, candidate := range s.Result.Candidates {
			previous[candidate.ID] = candidate
		}
	}
	drafts := map[string]*ScriptDiscoveryDraft{}
	selected := map[string]bool{}
	hasEcosystem := false
	for _, candidate := range result.Candidates {
		hasEcosystem = hasEcosystem || candidate.Ecosystem == s.Ecosystem
		old, exists := previous[candidate.ID]
		if exists && reflect.DeepEqual(old, candidate) && s.Drafts[candidate.ID] != nil {
			drafts[candidate.ID] = s.Drafts[candidate.ID]
			if s.Selected[candidate.ID] {
				selected[candidate.ID] = true
			}
		} else {
			copy := candidate
			if copy.WorkingDirectory == "." {
				copy.WorkingDirectory = ""
			}
			drafts[candidate.ID] = &ScriptDiscoveryDraft{Candidate: copy, Reviewed: !copy.NeedsInput}
		}
	}
	s.selectionOrder = slices.DeleteFunc(s.selectionOrder, func(id string) bool { return !selected[id] })
	s.Drafts, s.Selected, s.Result = drafts, selected, result
	s.completedWorktree = s.WorktreeID
	if !hasEcosystem {
		s.Ecosystem = "all"
	}
	return true
}

var scriptPlaceholder = regexp.MustCompile(`<(?:device|destination|value|build-directory|[\w-]+)>`)

func ScriptHasPlaceholder(command string) bool { return scriptPlaceholder.MatchString(command) }
func ScriptInputValid(input c.ScriptCreateInput) bool {
	raw, err := json.Marshal(input)
	if err != nil {
		return false
	}
	_, err = c.ParseScriptCreateInput(raw)
	return err == nil
}
func (s *ScriptDiscovery) Valid(projectID string, draft *ScriptDiscoveryDraft) bool {
	if draft == nil || !draft.Reviewed || ScriptHasPlaceholder(draft.Candidate.Command) {
		return false
	}
	return ScriptInputValid(c.ScriptCreateInput{ProjectID: projectID, Name: draft.Candidate.Name, Command: draft.Candidate.Command, WorkingDirectory: draft.Candidate.WorkingDirectory})
}
func scriptCommandKey(directory, command string) string {
	if directory == "" {
		directory = "."
	}
	return directory + "\x00" + strings.TrimRight(command, "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}
func (s *ScriptDiscovery) Added(candidate c.ScriptDiscoveryCandidate) bool {
	key := scriptCommandKey(candidate.WorkingDirectory, candidate.Command)
	for _, saved := range s.Saved {
		if scriptCommandKey(saved.WorkingDirectory, saved.Command) == key {
			return true
		}
	}
	return false
}

// Select preserves insertion order, including deselection followed by reselection.
func (s *ScriptDiscovery) Select(id string, selected bool) {
	if s.Selected == nil {
		s.Selected = map[string]bool{}
	}
	if selected && !s.Selected[id] {
		s.selectionOrder = append(s.selectionOrder, id)
	}
	if !selected {
		s.selectionOrder = slices.DeleteFunc(s.selectionOrder, func(value string) bool { return value == id })
	}
	s.Selected[id] = selected
}
func (s *ScriptDiscovery) Chosen(projectID string) []c.ScriptCreateInput {
	result := []c.ScriptCreateInput{}
	// The original Set preserves the order in which commands were selected.
	if s.Result == nil {
		return result
	}
	for _, id := range s.selectionOrder {
		draft := s.Drafts[id]
		if !s.Selected[id] || !s.Valid(projectID, draft) || s.Added(draft.Candidate) {
			continue
		}
		candidate := draft.Candidate
		result = append(result, c.ScriptCreateInput{ProjectID: projectID, Name: candidate.Name, Command: candidate.Command, WorkingDirectory: candidate.WorkingDirectory})
	}
	return result
}
func (s *ScriptDiscovery) Visible() []c.ScriptDiscoveryCandidate {
	result := []c.ScriptDiscoveryCandidate{}
	if s.Result == nil {
		return result
	}
	for _, original := range s.Result.Candidates {
		candidate := original
		if draft := s.Drafts[original.ID]; draft != nil {
			candidate = draft.Candidate
		}
		if s.Ecosystem != "" && s.Ecosystem != "all" && candidate.Ecosystem != s.Ecosystem {
			continue
		}
		added := s.Added(candidate)
		if s.Status == "added" && !added || s.Status == "notAdded" && added || s.Status == "selected" && !s.Selected[original.ID] {
			continue
		}
		if ScriptDiscoveryMatches(s.Query, candidate) {
			result = append(result, original)
		}
	}
	return result
}

// ScriptDiscoveryMatches preserves adjacent fuzzy path segments from the original search.
func ScriptDiscoveryMatches(query string, candidate c.ScriptDiscoveryCandidate) bool {
	lower := cases.Lower(language.Und)
	normalize := func(value string) string {
		value = strings.ReplaceAll(lower.String(value), `\`, "/")
		for strings.Contains(value, "//") {
			value = strings.ReplaceAll(value, "//", "/")
		}
		return strings.TrimPrefix(value, "./")
	}
	text := lower.String(candidate.Name + " " + candidate.Command + " " + candidate.Ecosystem)
	paths := append([]string{candidate.WorkingDirectory}, candidate.Sources...)
	subsequence := func(query, value string) bool {
		wanted := []rune(query)
		i := 0
		for _, r := range value {
			if i < len(wanted) && r == wanted[i] {
				i++
			}
		}
		return i == len(wanted)
	}
	for _, term := range strings.Fields(lower.String(strings.TrimSpace(query))) {
		if strings.Contains(text, term) {
			continue
		}
		normalized := normalize(term)
		segments := strings.FieldsFunc(normalized, func(r rune) bool { return r == '/' })
		match := false
		for _, p := range paths {
			p = normalize(p)
			if strings.Contains(p, normalized) {
				match = true
				break
			}
			parts := strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
			for start := 0; start+len(segments) <= len(parts) && len(segments) > 0; start++ {
				ok := true
				for i, segment := range segments {
					if !subsequence(segment, parts[start+i]) {
						ok = false
						break
					}
				}
				if ok {
					match = true
					break
				}
			}
			if match {
				break
			}
		}
		if !match {
			return false
		}
	}
	return true
}
