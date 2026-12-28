package runtime

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	// commandOutputKeep is how long the output of a reply's finished command
	// stays when no view shows it.
	commandOutputKeep = 10 * time.Minute
	// commandReleaseTimeout bounds asking an SSH host to release an output.
	commandReleaseTimeout = 10 * time.Second
)

// commandOutputs releases the output of finished commands run from Chat
// replies: at once when the person closes its Terminal, and after a while when
// no view shows it. It runs on this computer, which holds the views, also for
// commands on SSH hosts.
type commandOutputs struct {
	scripts  *ScriptService
	sessions *ChatViewStore
	keep     time.Duration

	mu sync.Mutex
	// kept holds the finished runs whose output is still there. It is nil once
	// the Runtime stops.
	kept map[scriptRunKey]*keptOutput
}

// keptOutput is the output of one finished run.
type keptOutput struct {
	startedAt string
	tab       string
	// shown is whether a view held the output's Tab when last looked at.
	shown bool
	timer *time.Timer
}

// ReleaseUnwatchedOutput follows command runs and Chat views to release output
// nobody looks at. The returned function ends that.
func (s *ScriptService) ReleaseUnwatchedOutput(events *RuntimeEventBus, sessions *ChatViewStore) func() {
	return s.releaseOutputAfter(commandOutputKeep, events, sessions)
}

func (s *ScriptService) releaseOutputAfter(keep time.Duration, events *RuntimeEventBus, sessions *ChatViewStore) func() {
	o := &commandOutputs{scripts: s, sessions: sessions, keep: keep, kept: map[scriptRunKey]*keptOutput{}}
	s.outputs = o
	stopRuns := events.On(func(envelope c.RuntimeEventEnvelope) {
		if run := envelope.Event.ScriptRun; run != nil {
			o.follow(*run)
		}
	})
	stopViews := sessions.OnWorktreeChanged(o.viewsChanged)
	return func() {
		stopRuns()
		stopViews()
		o.mu.Lock()
		defer o.mu.Unlock()
		for _, output := range o.kept {
			output.timer.Stop()
		}
		o.kept = nil
	}
}

// follow keeps the output of a run that ended, and forgets that of one that
// started again or whose Terminal is gone.
func (o *commandOutputs) follow(run c.ScriptRun) {
	if !c.IsReplyCommand(run.ScriptID) {
		return
	}
	key := scriptRunKey{run.WorktreeID, run.ScriptID}
	ended := run.State == "exited" && !run.Stopped && !run.OutputReleased
	o.mu.Lock()
	defer o.mu.Unlock()
	known := o.kept[key]
	if o.kept == nil || ended && known != nil && known.startedAt == run.StartedAt {
		return
	}
	if known != nil {
		known.timer.Stop()
		delete(o.kept, key)
	}
	if !ended {
		return
	}
	output := &keptOutput{startedAt: run.StartedAt, tab: run.TabID, shown: o.shows(key, run.TabID)}
	output.timer = time.AfterFunc(o.keep, func() { o.expire(key, output) })
	o.kept[key] = output
}

// viewsChanged releases the outputs whose Terminal was closed in the last view
// that showed it.
func (o *commandOutputs) viewsChanged(worktree string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for key, output := range o.kept {
		if key.worktree != worktree {
			continue
		}
		before := output.shown
		if output.shown = o.shows(key, output.tab); before && !output.shown {
			// A host may take a while to answer.
			go o.release(key, output)
		}
	}
}

// expire releases an output that no view shows. One that is shown goes when
// its Terminal is closed.
func (o *commandOutputs) expire(key scriptRunKey, output *keptOutput) {
	o.mu.Lock()
	output.shown = o.shows(key, output.tab)
	due := o.kept[key] == output && !output.shown
	o.mu.Unlock()
	if due {
		o.release(key, output)
	}
}

// release ends an output's Terminal, whose run then reports that. One that
// cannot be reached, as on a host that is not connected, is tried again later.
func (o *commandOutputs) release(key scriptRunKey, output *keptOutput) {
	ctx, cancel := context.WithTimeout(context.Background(), commandReleaseTimeout)
	defer cancel()
	if err := o.scripts.releaseOutput(ctx, key); err == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.kept[key] == output {
		output.timer.Reset(o.keep)
	}
}

// shows reports whether a view holds an output's Tab. When that cannot be
// told, the output stays.
func (o *commandOutputs) shows(key scriptRunKey, tab string) bool {
	shown, err := o.sessions.ShowsTab(key.worktree, tab)
	if err != nil {
		log.Printf("Views of a command's output could not be read: %v", err)
	}
	return shown || err != nil
}

// releaseOutput releases a finished command's output where the command ran. It
// never starts a sign-in to an SSH host.
func (s *ScriptService) releaseOutput(ctx context.Context, key scriptRunKey) error {
	profile, err := s.profile(key.worktree)
	if err != nil {
		return err
	}
	if profile == "" {
		s.runs.releaseOutput(key)
		return nil
	}
	client := s.connectedHost(key.worktree)
	if client == nil {
		return sshPromptError("SSH_CONNECTION_LOST", "The SSH host is not connected.")
	}
	params, err := json.Marshal(c.ScriptRunInput{WorktreeID: key.worktree, ScriptID: key.script})
	if err != nil {
		return err
	}
	_, err = client.Request(ctx, "script.run.release", params, RemoteRPCOptions{})
	return err
}

// releaseOutput ends a finished run's Terminal and announces it. A live run is
// left alone.
func (r *scriptRuns) releaseOutput(key scriptRunKey) *c.ScriptRun {
	r.mu.Lock()
	run := r.runs[key]
	if run == nil || run.State != "exited" || run.OutputReleased {
		r.mu.Unlock()
		return r.get(key)
	}
	run.OutputReleased = true
	released := *run
	r.mu.Unlock()
	r.terminals.releaseCommand(key)
	r.publish(released)
	return &released
}
