package runtime

import (
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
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

	closeOnce sync.Once
}

// startLineProcess launches a Provider CLI whose lifetime is its own rather
// than the turn's. It takes ownership of launch.
func (service *ChatService) startLineProcess(thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, launch mcpLaunch) (*lineProcess, error) {
	processCtx, stop := context.WithCancel(context.Background())
	cmd, in, out, err := startCatalogCommand(processCtx, config.BinaryPath, args, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind})
	if err != nil {
		stop()
		launch.cleanup()
		return nil, err
	}
	p := &lineProcess{cmd: cmd, stop: stop, in: in, lines: make(chan []byte, 1024), exited: make(chan struct{}), launch: launch}
	ownProviderPIDs.Store(cmd.Process.Pid, struct{}{})
	p.release = service.resources.observeProcess(thread.WorkspaceID, "chat", thread.Title, func() int { return cmd.Process.Pid })
	go func() {
		defer close(p.lines)
		for out.Scan() {
			line := append([]byte(nil), out.Bytes()...)
			select {
			case p.lines <- line:
			case <-processCtx.Done():
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		close(p.exited)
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

func (p *lineProcess) send(message map[string]any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.in).Encode(message)
}

// close ends input so the CLI can exit on its own, then stops it.
func (p *lineProcess) close() {
	p.closeOnce.Do(func() {
		_ = p.in.Close()
		select {
		case <-p.exited:
		case <-time.After(2 * time.Second):
			p.stop()
			select {
			case <-p.exited:
			case <-time.After(3 * time.Second):
			}
		}
		p.stop()
		ownProviderPIDs.Delete(p.cmd.Process.Pid)
		p.release()
		p.launch.cleanup()
	})
}

// idle consumes output between turns, such as session status updates.
func (p *lineProcess) idle(stop <-chan struct{}, activity func()) {
	for {
		select {
		case <-stop:
			return
		case _, ok := <-p.lines:
			if !ok {
				return
			}
			activity()
		}
	}
}
