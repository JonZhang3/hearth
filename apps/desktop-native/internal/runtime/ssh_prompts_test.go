package runtime

import (
	"errors"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func requireSSHCode(t *testing.T, err error, code string) {
	t.Helper()
	var value *c.RuntimeError
	if !errors.As(err, &value) || value.Code != code {
		t.Fatalf("error=%v, want %s", err, code)
	}
}
func awaitSSH(t *testing.T, future <-chan SSHAnswerResult) SSHAnswerResult {
	t.Helper()
	select {
	case result := <-future:
		return result
	case <-time.After(time.Second):
		t.Fatal("authentication did not settle")
		return SSHAnswerResult{}
	}
}

func TestSSHPromptGenerationAndScopeOwnership(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("ssh-test")
	defer bus.Close()
	manager := NewSSHPromptManager(bus)
	defer manager.Close()
	first, _ := manager.NewScope("same-host")
	second, _ := manager.NewScope("same-host")
	a, err := first.Ask(SSHQuestion{Kind: "password", Message: "first"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.Ask(SSHQuestion{Kind: "password", Message: "second"})
	if err != nil {
		t.Fatal(err)
	}
	prompts := manager.List()
	requireSSHCode(t, manager.Answer(c.SSHPromptAnswer{ID: prompts[0].ID, Generation: second.Generation(), Accepted: true}), "SSH_PROMPT_EXPIRED")
	if len(manager.List()) != 2 {
		t.Fatal("wrong-generation answer consumed a live prompt")
	}
	first.Close()
	requireSSHCode(t, awaitSSH(t, a).Err, "SSH_AUTHENTICATION_CANCELED")
	if left := manager.List(); len(left) != 1 || left[0].Generation != second.Generation() {
		t.Fatal("detaching one generation canceled another")
	}
	secret := "second-secret"
	if err = manager.Answer(c.SSHPromptAnswer{ID: prompts[1].ID, Generation: second.Generation(), Accepted: true, Value: &secret}); err != nil {
		t.Fatal(err)
	}
	if result := awaitSSH(t, b); result.Err != nil || result.Value != secret {
		t.Fatalf("second authentication failed: %v", result.Err)
	}
	requireSSHCode(t, manager.Answer(c.SSHPromptAnswer{ID: prompts[1].ID, Generation: second.Generation(), Accepted: true}), "SSH_PROMPT_EXPIRED")
	_, err = first.Ask(SSHQuestion{Kind: "password"})
	requireSSHCode(t, err, "SSH_CONNECTION_STALE")
}

func TestSSHPromptReentrantAnswerClosesBeforeResult(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("ssh-test")
	defer bus.Close()
	manager := NewSSHPromptManager(bus)
	defer manager.Close()
	scope, _ := manager.NewScope("host")
	var events []string
	bus.On(func(envelope c.RuntimeEventEnvelope) {
		events = append(events, envelope.Event.Type)
		if envelope.Event.Type == "ssh.prompt" {
			prompt := envelope.Event.SSH.Prompt
			if len(manager.List()) != 1 {
				t.Fatal("published prompt not available to readers")
			}
			secret := "must-not-be-host-key-result"
			if err := manager.Answer(c.SSHPromptAnswer{ID: prompt.ID, Generation: prompt.Generation, Accepted: true, Value: &secret}); err != nil {
				t.Fatal(err)
			}
		}
		if envelope.Event.Type == "ssh.prompt.closed" && len(manager.List()) != 0 {
			t.Fatal("closed prompt still answerable")
		}
	})
	future, err := scope.Ask(SSHQuestion{Kind: "host-key", Message: "trust?"})
	if err != nil {
		t.Fatal(err)
	}
	result := awaitSSH(t, future)
	if result.Err != nil || result.Value != "yes" || len(events) != 2 || events[1] != "ssh.prompt.closed" {
		t.Fatal("host-key resolution or close ordering differs")
	}
}

func TestSSHPromptLimitTimeoutAndShutdownReleaseAllWaiters(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("ssh-test")
	defer bus.Close()
	manager := NewSSHPromptManager(bus)
	defer manager.Close()
	scope, _ := manager.NewScope("host")
	futures := []<-chan SSHAnswerResult{}
	for i := 0; i < 16; i++ {
		future, err := scope.Ask(SSHQuestion{Kind: "challenge"})
		if err != nil {
			t.Fatal(err)
		}
		futures = append(futures, future)
	}
	_, err := scope.Ask(SSHQuestion{Kind: "password"})
	requireSSHCode(t, err, "SSH_PROMPT_LIMIT")
	manager.mu.Lock()
	pending := manager.pending[0]
	manager.mu.Unlock()
	manager.expire(pending)
	requireSSHCode(t, awaitSSH(t, futures[0]).Err, "SSH_AUTHENTICATION_TIMEOUT")
	// A stopped timer may already be runnable: it must not settle a second time.
	manager.expire(pending)
	manager.Close()
	for _, future := range futures[1:] {
		requireSSHCode(t, awaitSSH(t, future).Err, "SSH_AUTHENTICATION_CANCELED")
	}
	if len(manager.List()) != 0 {
		t.Fatal("shutdown leaked authentication")
	}
	_, err = manager.NewScope("host")
	requireSSHCode(t, err, "RUNTIME_CLOSED")
}

func TestSSHPromptConcurrentAnswerAndDetachSettleExactlyOnce(t *testing.T) {
	t.Parallel()
	bus, _ := NewRuntimeEventBus("ssh-test")
	defer bus.Close()
	manager := NewSSHPromptManager(bus)
	defer manager.Close()
	for i := 0; i < 30; i++ {
		scope, _ := manager.NewScope("host")
		future, err := scope.Ask(SSHQuestion{Kind: "password"})
		if err != nil {
			t.Fatal(err)
		}
		prompt := manager.List()[0]
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			err := manager.Answer(c.SSHPromptAnswer{ID: prompt.ID, Generation: prompt.Generation, Accepted: true})
			if err != nil {
				var runtimeError *c.RuntimeError
				if !errors.As(err, &runtimeError) || runtimeError.Code != "SSH_PROMPT_EXPIRED" {
					t.Error(err)
				}
			}
		}()
		go func() { defer wg.Done(); scope.Close() }()
		wg.Wait()
		result := awaitSSH(t, future)
		if result.Err != nil {
			requireSSHCode(t, result.Err, "SSH_AUTHENTICATION_CANCELED")
		}
		if _, open := <-future; open {
			t.Fatal("authentication settled more than once")
		}
	}
}
