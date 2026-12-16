package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// piProcess is a Pi RPC process bound to the session file it opened.
type piProcess struct {
	*lineProcess
	session          string
	directSessionID  string // Set once a turn has confirmed which session it has.
	side             bool
	legacySettlement bool
	stepLimit        time.Duration
}

// piLaunchFingerprint covers what a Pi process reads at launch.
func (service *ChatService) piLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	dir := hookTarget("pi", env, home, cwd).Directory
	return service.providerLaunchFingerprint(config, cwd, env,
		filepath.Join(dir, "settings.json"), filepath.Join(dir, "auth.json"), filepath.Join(dir, "models.json"),
		filepath.Join(cwd, ".pi", "settings.json")) + ":" + service.skills.disabledRevision()
}

// startPiProcess launches Pi in RPC mode on a session file, or a new session.
func (service *ChatService) startPiProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, session string) (*piProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	args := append(append([]string{}, launch.arguments...), "--mode", "rpc")
	if thread.IsSideChat() {
		args = append(args, "--append-system-prompt", sideChatBoundary+"\n\n"+sideReadInstruction(*thread.ParentThreadID))
	}
	if launch.browserPolicy != "" {
		args = append(args, "--append-system-prompt", launch.browserPolicy)
	}
	if session != "" {
		args = append(args, "--session", session)
	}
	// Pi added the agent_settled RPC event in 0.80.4. An unknown version
	// keeps the safer settlement requirement. Asking Pi itself costs a launch,
	// so only an older installation, which may have been updated since, is asked.
	legacy := false
	if !service.providerVersionAtLeast(config.InstanceID, "0.80.4") {
		version, _ := providers.ProbeVersion(ctx, providers.Executable{Path: config.BinaryPath}, cwd, probeEnvironmentEntries(env))
		legacy = version != "" && compareMaintenanceVersions(version, "0.80.4") < 0
	}
	base, err := service.startLineProcess(thread, config, cwd, env, args, launch)
	if err != nil {
		return nil, err
	}
	return &piProcess{lineProcess: base, session: session, side: thread.IsSideChat(), legacySettlement: legacy, stepLimit: cmp.Or(service.piStepLimit, piStepLimit)}, nil
}

// providerVersionAtLeast reports what the last check of an installation found.
func (service *ChatService) providerVersionAtLeast(instanceID, version string) bool {
	if service.registry == nil {
		return false
	}
	snap := service.registry.Snapshot(instanceID)
	return snap != nil && snap.Version != nil && compareMaintenanceVersions(*snap.Version, version) >= 0
}

// idle keeps a reply of a process no turn has used yet for the first message: a
// Chat the user only drafts in must not begin a turn, and its session is unknown.
func (p *piProcess) idle(stop <-chan struct{}, activity func()) bool {
	for !p.replying || p.directSessionID == "" {
		select {
		case <-stop:
			return false
		case line, ok := <-p.lines:
			if !ok {
				return false
			}
			p.hold(line)
			activity()
		}
	}
	return true
}

// hold keeps what Pi reports from the start of a run no turn reads, such as one
// an extension began. Once the run has something to show, Pi is replying. A run
// that ends before then leaves nothing to read.
func (p *piProcess) hold(line []byte) {
	var event map[string]any
	if p.side || json.Unmarshal(line, &event) != nil {
		return
	}
	switch kind := event["type"]; {
	case p.replying:
	case kind == "agent_start":
		p.held = nil
	case len(p.held) == 0:
		return
	case kind == "agent_settled" || kind == "agent_end" && p.legacySettlement && event["willRetry"] != true:
		p.held = nil
		return
	case kind == "message_start" && chatProviderObject(event, "message")["role"] == "assistant", kind == "extension_ui_request":
		p.replying = true
	}
	p.held = append(p.held, line)
}

// piStopGrace is how long Pi may take to stop a turn before its process ends.
const piStopGrace = 2 * time.Second

// Limits on what comes before the message. Pi answers nothing until its
// extensions have loaded, which can include downloading them, and then answers
// each request at once unless an extension holds it up.
const (
	piLaunchLimit = 10 * time.Minute
	piStepLimit   = time.Minute
)

// stopTurn asks Pi to abandon its turn and reports whether it came to rest,
// with the session ready for the next turn.
func (p *piProcess) stopTurn() bool {
	id := uuid.NewString()
	if p.send(map[string]any{"type": "abort", "id": id}) != nil {
		return false
	}
	deadline := time.After(piStopGrace)
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				return false
			}
			var response struct {
				Type, ID string
				Success  bool
			}
			// Pi answers once the turn and its tools have ended.
			if json.Unmarshal(line, &response) == nil && response.Type == "response" && response.ID == id {
				return response.Success
			}
		case <-deadline:
			return false
		}
	}
}

func (service *ChatService) prewarmPi(thread c.ChatThread, target *chatLaunchTarget) {
	if thread.InteractionMode == "plan" {
		return
	}
	cwd := target.worktree.Path
	target.env["PI_SKIP_VERSION_CHECK"] = "1"
	var session string
	if native := target.native; native != nil && native.ResumeCursor != nil {
		session = native.ResumeCursor.ThreadID
		if _, ok := statSessionFile(session); !ok {
			return
		}
	}
	fingerprint := service.piLaunchFingerprint(target.config, cwd, target.env, target.home)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startPiProcess(ctx, thread, target.config, cwd, target.env, session)
		if err != nil {
			return nil, "", err
		}
		return process, session, nil
	})
}
