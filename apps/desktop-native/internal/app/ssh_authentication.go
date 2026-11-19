package app

import (
	"context"
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHAuthenticationAPI separates prompt presentation from transport and secrets.
type SSHAuthenticationAPI interface {
	ListSSHPrompts(context.Context) ([]c.SSHPrompt, error)
	AnswerSSHPrompt(context.Context, c.SSHPromptAnswer) error
	OnSSHConnectionEvent(func(c.SSHConnectionEvent)) func()
}
type SSHAuthenticationSnapshot struct {
	Prompt *c.SSHPrompt
	Value  string
	Error  string
	Busy   bool
}

// SSHAuthenticationController mirrors the permanently mounted original dialog.
// All methods and effects belong to the UI dispatcher. Only RPCs run off-thread.
// Mount at application scope, not in Settings, to preserve pending authentication.
type SSHAuthenticationController struct {
	ctx                 context.Context
	api                 SSHAuthenticationAPI
	dispatch            func(func())
	changed             func()
	userError           func(error, string) string
	mounted             bool
	lifetime            uint64
	stop                func()
	loading             bool
	closed              map[string]bool
	prompts             []c.SSHPrompt
	selectedHost        string
	authenticationHosts map[string]int
	view                SSHAuthenticationSnapshot
	presentation        uint64
}

func NewSSHAuthenticationController(ctx context.Context, api SSHAuthenticationAPI, dispatch func(func()), changed func(), userError func(error, string) string) *SSHAuthenticationController {
	if ctx == nil || api == nil || dispatch == nil || changed == nil || userError == nil {
		panic("SSH authentication requires Runtime, UI dispatcher and error translator")
	}
	return &SSHAuthenticationController{ctx: ctx, api: api, dispatch: dispatch, changed: changed, userError: userError}
}
func (s *SSHAuthenticationController) Mount() {
	if s.mounted {
		return
	}
	s.mounted = true
	s.lifetime++
	lifetime := s.lifetime
	s.loading = true
	s.closed = map[string]bool{}
	s.stop = s.api.OnSSHConnectionEvent(func(event c.SSHConnectionEvent) {
		// Detach producer memory before crossing the dispatcher boundary.
		raw, err := json.Marshal(event)
		if err != nil {
			return
		}
		event, err = c.ParseSSHConnectionEvent(raw)
		if err != nil {
			return
		}
		s.dispatch(func() {
			if s.mounted && s.lifetime == lifetime {
				s.receive(event)
			}
		})
	})
	go func() {
		pending, err := s.api.ListSSHPrompts(s.ctx)
		s.dispatch(func() {
			if !s.mounted || s.lifetime != lifetime {
				return
			}
			if err == nil {
				current := map[string]bool{}
				for _, prompt := range s.prompts {
					current[prompt.ID] = true
				}
				merged := []c.SSHPrompt{}
				for _, prompt := range pending {
					if !s.closed[prompt.ID] && !current[prompt.ID] {
						merged = append(merged, prompt)
					}
				}
				s.prompts = append(merged, s.prompts...)
			}
			s.loading = false
			s.closed = nil
			s.selectPrompt()
		})
	}()
}
func (s *SSHAuthenticationController) Unmount() {
	if !s.mounted {
		return
	}
	s.mounted = false
	s.lifetime++
	s.stop()
	s.stop = nil
	s.prompts = nil
	s.closed = nil
	s.loading = false
	s.view = SSHAuthenticationSnapshot{}
	s.presentation++
}
func (s *SSHAuthenticationController) receive(event c.SSHConnectionEvent) {
	switch event.Type {
	case "ssh.prompt":
		s.remove(event.Prompt.ID)
		s.prompts = append(s.prompts, *event.Prompt)
	case "ssh.prompt.closed":
		if s.loading {
			s.closed[event.ID] = true
		}
		s.remove(event.ID)
	default:
		return
	}
	s.selectPrompt()
}
func (s *SSHAuthenticationController) remove(id string) {
	result := s.prompts[:0]
	for _, prompt := range s.prompts {
		if prompt.ID != id {
			result = append(result, prompt)
		}
	}
	s.prompts = result
}

// SetScope receives the host of the active native window's Workspace and the
// explicit-operation claims. Explicit operations take precedence over selection.
func (s *SSHAuthenticationController) SetScope(selectedHost string, authenticationHosts map[string]int) {
	s.selectedHost = selectedHost
	s.authenticationHosts = map[string]int{}
	for id, count := range authenticationHosts {
		s.authenticationHosts[id] = count
	}
	s.selectPrompt()
}
func (s *SSHAuthenticationController) selectPrompt() {
	var selected *c.SSHPrompt
	for _, prompt := range s.prompts {
		if s.authenticationHosts[prompt.ConnectionProfileID] > 0 {
			copy := prompt
			selected = &copy
			break
		}
	}
	if selected == nil {
		for _, prompt := range s.prompts {
			if prompt.ConnectionProfileID == s.selectedHost {
				copy := prompt
				selected = &copy
				break
			}
		}
	}
	oldID, newID := "", ""
	if s.view.Prompt != nil {
		oldID = s.view.Prompt.ID
	}
	if selected != nil {
		newID = selected.ID
	}
	if oldID != newID {
		s.presentation++
		s.view = SSHAuthenticationSnapshot{}
	}
	s.view.Prompt = selected
	s.changed()
}
func (s *SSHAuthenticationController) Snapshot() SSHAuthenticationSnapshot {
	result := s.view
	if result.Prompt != nil {
		copy := *result.Prompt
		if copy.Fingerprint != nil {
			v := *copy.Fingerprint
			copy.Fingerprint = &v
		}
		if copy.Algorithm != nil {
			v := *copy.Algorithm
			copy.Algorithm = &v
		}
		result.Prompt = &copy
	}
	return result
}
func (s *SSHAuthenticationController) SetValue(value string) {
	if s.view.Prompt != nil && !s.view.Busy {
		s.view.Value = value
		s.changed()
	}
}

// Answer leaves success busy until the authoritative closed event arrives. A
// late failure cannot reopen or alter a different prompt's secret input.
func (s *SSHAuthenticationController) Answer(accepted bool) {
	if !s.mounted || s.view.Prompt == nil || s.view.Busy {
		return
	}
	prompt := *s.view.Prompt
	input := c.SSHPromptAnswer{ID: prompt.ID, Generation: prompt.Generation, Accepted: accepted}
	if accepted && prompt.Kind != "host-key" {
		value := s.view.Value
		input.Value = &value
	}
	s.view.Busy = true
	s.view.Error = ""
	s.changed()
	lifetime, presentation := s.lifetime, s.presentation
	go func() {
		err := s.api.AnswerSSHPrompt(s.ctx, input)
		s.dispatch(func() {
			if !s.mounted || s.lifetime != lifetime || s.presentation != presentation {
				return
			}
			if err != nil {
				s.view.Error = s.userError(err, "userErrors.ssh")
				s.view.Busy = false
			} else {
				s.view.Value = ""
			}
			s.changed()
		})
	}()
}

// SSHAuthenticationHost resolves the requesting window before pending selection
// and the main workspace. Detached-window identity is supplied by the window owner.
func SSHAuthenticationHost(projects []c.ProjectWithWorkspaces, navigation ProjectNavigationState, presentedWorkspaceID *string) string {
	workspaceID := presentedWorkspaceID
	if workspaceID == nil {
		workspaceID = navigation.SelectingWorkspaceID
	}
	if workspaceID == nil && navigation.Application != nil && navigation.Application.CurrentView == "workspace" {
		workspaceID = navigation.Application.CurrentWorkspaceID
	}
	if workspaceID == nil {
		return ""
	}
	for _, project := range projects {
		for _, workspace := range project.Workspaces {
			if workspace.ID != *workspaceID {
				continue
			}
			if workspace.BindingID == nil || project.HostBindings == nil {
				return ""
			}
			for _, binding := range *project.HostBindings {
				if binding.ID == *workspace.BindingID && binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil {
					return *binding.Host.ConnectionProfileID
				}
			}
			return ""
		}
	}
	return ""
}
