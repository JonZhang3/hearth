package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHTargetLifecycle contains the original host's required mutation guards and
// cleanup owners. Production must supply real connection/passwordless/browser
// managers; absent implementations must not be replaced with permissive no-ops.
type SSHTargetLifecycle interface {
	AssertPasswordlessIdle(string) error
	AssertConnectionRemovable(string) error
	ForgetPasswordless(context.Context, string) error
	CloseBrowserHost(string)
}
type SSHTargetService struct {
	targets   *SSHTargetManager
	discovery SSHConfigDiscovery
	lifecycle SSHTargetLifecycle
}

func NewSSHTargetService(targets *SSHTargetManager, discovery SSHConfigDiscovery, lifecycle SSHTargetLifecycle) *SSHTargetService {
	if targets == nil || discovery.Glob == nil || lifecycle == nil {
		panic("SSH target service requires discovery and lifecycle owners")
	}
	return &SSHTargetService{targets: targets, discovery: discovery, lifecycle: lifecycle}
}
func (s *SSHTargetService) Handle(ctx context.Context, request c.Request) (any, error) {
	input, err := c.ParseSSHTargetParams(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	switch request.Method {
	case "sshTarget.list":
		return s.targets.List()
	case "sshTarget.add":
		return s.targets.Add(input.Target)
	case "sshTarget.update":
		if err = s.lifecycle.AssertPasswordlessIdle(input.ID); err != nil {
			return nil, err
		}
		if err = s.lifecycle.AssertConnectionRemovable(input.ID); err != nil {
			return nil, err
		}
		return s.targets.Update(input.ID, input.Patch)
	case "sshTarget.remove":
		if err = s.lifecycle.AssertPasswordlessIdle(input.ID); err != nil {
			return nil, err
		}
		if err = s.lifecycle.AssertConnectionRemovable(input.ID); err != nil {
			return nil, err
		}
		previous, err := s.targets.Require(input.ID)
		if err != nil {
			return nil, err
		}
		removed, err := s.targets.Remove(input.ID)
		if err != nil {
			return nil, err
		}
		if err = s.lifecycle.ForgetPasswordless(ctx, input.ID); err != nil {
			if _, restoreErr := s.targets.storage.SaveSSHTarget(*previous); restoreErr != nil {
				return nil, restoreErr
			}
			return nil, err
		}
		s.lifecycle.CloseBrowserHost(input.ID)
		return c.SSHTargetRemoveResult{Removed: removed}, nil
	case "sshTarget.listConfigHosts":
		return s.targets.ListConfigHosts(s.discovery, input.Query)
	case "sshTarget.importConfig":
		targets, err := s.targets.List()
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			if err = s.lifecycle.AssertPasswordlessIdle(target.ID); err != nil {
				return nil, err
			}
		}
		targets, err = s.targets.List()
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			if err = s.lifecycle.AssertConnectionRemovable(target.ID); err != nil {
				return nil, err
			}
		}
		targets, err = s.targets.ImportConfig(s.discovery, input.Aliases)
		if err != nil {
			return nil, err
		}
		return c.SSHTargetImportResult{Targets: targets}, nil
	case "sshTarget.resolve":
		return s.targets.Resolve(ctx, input.ID)
	}
	panic("validated SSH target method was not handled")
}
