package runtime

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// lineProcess is a Provider CLI that exchanges JSON lines over stdio and can
// serve several turns. One reader owns lines at a time: a turn, a control
// exchange between turns, or the pool's idle drain.
type lineProcess struct {
	cmd     *exec.Cmd
	stop    context.CancelFunc
	in      io.WriteCloser
	writeMu sync.Mutex
	lines   chan []byte
	exited  chan struct{}
	launch  mcpLaunch
	release func()
	errors  *providers.OutputTail
	// fingerprint is the launch the process runs with. A turn that adopts a
	// running process must not pass it off as launched with newer settings.
	fingerprint string

	// Owned by whoever reads lines.
	held     [][]byte // Output a turn must read before the stream.
	replying bool     // The held output includes part of a reply.

	closeOnce  sync.Once
	terminated atomic.Bool
}

// startLineProcess launches a Provider CLI whose lifetime is its own rather
// than the turn's. It takes ownership of launch.
func (service *ChatService) startLineProcess(thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, launch mcpLaunch) (*lineProcess, error) {
	processCtx, stop := context.WithCancel(context.Background())
	// The command's own pipe closes as soon as the process exits, which drops
	// output not read yet, such as the reason a CLI gives before it quits.
	var written, reported *os.File
	var diagnostics io.ReadCloser
	tail := &providers.OutputTail{}
	cmd, in, out, err := startProviderCommand(processCtx, config.BinaryPath, args, providers.ProbeCommandOptions{Cwd: cwd, Env: append(probeEnvironmentEntries(env), chatThreadVariable+"="+config.Kind+":"+thread.ID), Kind: config.Kind}, func(cmd *exec.Cmd) (io.ReadCloser, error) {
		if written != nil { // An earlier attempt to launch failed.
			_, _, _ = written.Close(), reported.Close(), diagnostics.Close()
			written = nil
		}
		ownProcessGroup(cmd)
		read, write, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		readErrors, writeErrors, err := os.Pipe()
		if err != nil {
			_, _ = read.Close(), write.Close()
			return nil, err
		}
		cmd.Stdout, written = write, write
		cmd.Stderr, reported, diagnostics = writeErrors, writeErrors, readErrors
		return read, nil
	})
	if written != nil {
		_, _ = written.Close(), reported.Close()
	}
	if err != nil {
		if diagnostics != nil {
			_ = diagnostics.Close()
		}
		stop()
		launch.cleanup()
		return nil, err
	}
	reportedAll := make(chan struct{})
	go func() {
		// Read on after the process exits: what it left running can still
		// write here, and would end if nobody read.
		_, _ = io.Copy(tail, diagnostics)
		_ = diagnostics.Close()
		close(reportedAll)
	}()
	p := &lineProcess{cmd: cmd, stop: stop, in: in, lines: make(chan []byte, 1024), exited: make(chan struct{}), launch: launch, errors: tail}
	ownProviderPIDs.Store(cmd.Process.Pid, struct{}{})
	service.lineProcesses.Store(p, struct{}{})
	release := service.resources.observeProcess(thread.WorktreeID, "chat", thread.Title, func() int { return cmd.Process.Pid })
	p.release = func() {
		service.lineProcesses.Delete(p)
		release()
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		defer close(p.lines)
		lines := providerLines(out)
		for lines.Scan() {
			line := append([]byte(nil), lines.Bytes()...)
			select {
			case p.lines <- line:
			case <-processCtx.Done():
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		select {
		case <-reportedAll:
		case <-time.After(100 * time.Millisecond):
		}
		close(p.exited)
		// A process it left behind can hold the output open.
		select {
		case <-drained:
		case <-time.After(time.Second):
		}
		_ = out.Close()
	}()
	return p, nil
}

func (p *lineProcess) PID() int { return p.cmd.Process.Pid }

func (p *lineProcess) alive() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// ended adds what the CLI wrote to stderr to err. It is for a CLI that closed
// its output, which it does by quitting.
func (p *lineProcess) ended(err error) error {
	select {
	case <-p.exited:
	case <-time.After(time.Second):
	}
	return withProviderOutput(err, p.errors)
}

func (p *lineProcess) send(message map[string]any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.in).Encode(message)
}

// close ends input so the CLI can exit on its own, then stops it.
func (p *lineProcess) close() {
	p.closeOnce.Do(func() {
		_ = p.in.Close()
		if !p.gone(2 * time.Second) {
			// Claude stays up while its background commands run. It ends them
			// when asked to stop, but a killed Claude leaves them running.
			p.terminate()
			if !p.gone(3 * time.Second) {
				signalProcessGroup(p.cmd, syscall.SIGKILL)
				p.gone(3 * time.Second)
			}
		}
		p.stop()
		ownProviderPIDs.Delete(p.cmd.Process.Pid)
		p.release()
		p.launch.cleanup()
	})
}

// end stops the CLI without letting it finish what it is doing, and waits until
// it exits, so nothing it started can overlap the next process of its session.
func (p *lineProcess) end() {
	if p.alive() {
		p.terminate()
	}
	p.close()
}

// The desktop kills a closing Runtime after 3 seconds. Stopping each CLI must
// leave time in that to close everything else.
const (
	shutdownTerminate = 500 * time.Millisecond
	shutdownKill      = 2 * time.Second
)

// hurryLineProcesses bounds how long the CLIs of a closing service may take to
// exit. The returned function ends this once none are left.
func (service *ChatService) hurryLineProcesses() func() {
	each := func(act func(*lineProcess)) func() {
		return func() {
			service.lineProcesses.Range(func(key, _ any) bool {
				act(key.(*lineProcess))
				return true
			})
		}
	}
	// A killed Claude leaves its background commands running, so even an idle
	// one is asked to stop first.
	terminate := time.AfterFunc(shutdownTerminate, each(func(p *lineProcess) {
		if p.alive() {
			p.terminate()
		}
	}))
	kill := time.AfterFunc(shutdownKill, each(func(p *lineProcess) {
		if p.alive() || p.terminated.Load() && !processGroupGone(p.cmd) {
			signalProcessGroup(p.cmd, syscall.SIGKILL)
		}
	}))
	return func() {
		terminate.Stop()
		kill.Stop()
	}
}

func (p *lineProcess) terminate() {
	p.terminated.Store(true)
	signalProcessGroup(p.cmd, syscall.SIGTERM)
}

// gone waits until the process has exited. One that was told to stop is gone
// only once everything in its group is, as a wrapper script exits before the
// CLI it runs. What a process leaves behind when it exits by itself may stay.
func (p *lineProcess) gone(limit time.Duration) bool {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if !p.alive() && (!p.terminated.Load() || processGroupGone(p.cmd)) {
			return true
		}
		select {
		case <-deadline.C:
			return false
		case <-tick.C:
		}
	}
}

// idle consumes output between turns, such as session status updates.
func (p *lineProcess) idle(stop <-chan struct{}, activity func()) bool {
	for {
		select {
		case <-stop:
			return false
		case _, ok := <-p.lines:
			if !ok {
				return false
			}
			activity()
		}
	}
}

func (p *lineProcess) working() bool { return false }

// takeHeld hands the held output to the turn that reads the process next.
func (p *lineProcess) takeHeld() chan []byte {
	held := make(chan []byte, len(p.held))
	for _, line := range p.held {
		held <- line
	}
	p.held, p.replying = nil, false
	return held
}
