package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type accountLoginTask struct {
	done   chan struct{}
	result *c.ProviderAccountState
	err    error
}

// accountLoginTasks shares sign-ins by operation key while reserving the same
// per-instance queue as selection/removal. Cancellation affects only the
// currently running login, never a queued login or another Provider instance.
type accountLoginTasks struct {
	mu          sync.Mutex
	queue       *KeyedOperationQueue
	lifetime    context.Context
	tasks       map[string]*accountLoginTask
	controllers map[string]context.CancelFunc
	output      map[string]string
	input       map[string]func(string)
	secret      map[string]bool // Sign-ins whose answers must not be shown.
}

func newAccountLoginTasks(queue *KeyedOperationQueue) *accountLoginTasks {
	return &accountLoginTasks{queue: queue, lifetime: context.Background(), tasks: map[string]*accountLoginTask{}, controllers: map[string]context.CancelFunc{}, output: map[string]string{}, input: map[string]func(string){}, secret: map[string]bool{}}
}

func (l *accountLoginTasks) begin(key, instance string, operation func(context.Context) (*c.ProviderAccountState, error)) func() (*c.ProviderAccountState, error) {
	l.mu.Lock()
	task := l.tasks[key]
	if task == nil {
		task = &accountLoginTask{done: make(chan struct{})}
		l.tasks[key] = task
		run := l.queue.enqueue(instance, func() (any, error) {
			ctx, cancel := context.WithCancel(l.lifetime)
			l.mu.Lock()
			l.controllers[instance] = cancel
			l.mu.Unlock()
			defer func() {
				l.mu.Lock()
				delete(l.controllers, instance)
				delete(l.secret, instance)
				l.mu.Unlock()
				cancel()
			}()
			return operation(ctx)
		})
		go func() {
			value, err := run()
			l.mu.Lock()
			if value != nil {
				task.result = value.(*c.ProviderAccountState)
			}
			task.err = err
			delete(l.tasks, key)
			close(task.done)
			l.mu.Unlock()
		}()
	}
	l.mu.Unlock()
	return func() (*c.ProviderAccountState, error) {
		<-task.done
		if task.err != nil || task.result == nil {
			return nil, task.err
		}
		// Go consumers may run concurrently; each receives its own validated DTO.
		raw, err := json.Marshal(task.result)
		if err != nil {
			return nil, err
		}
		return c.ParseProviderAccountState(raw)
	}
}

func (l *accountLoginTasks) cancel(instance string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cancel := l.controllers[instance]
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// interaction connects a sign-in to its dialog. secret keeps what the person
// answers off the screen.
func (l *accountLoginTasks) interaction(instance string, secret bool) (func(string), func(func(string))) {
	l.mu.Lock()
	l.secret[instance] = secret
	delete(l.output, instance)
	l.mu.Unlock()
	return func(text string) { l.mu.Lock(); l.output[instance] = sshUTF16Tail(text, 32768); l.mu.Unlock() }, func(write func(string)) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if write == nil {
			delete(l.input, instance)
			delete(l.output, instance)
		} else {
			l.input[instance] = write
		}
	}
}
func (l *accountLoginTasks) progress(instance string) (text string, active, secret bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	active = l.controllers[instance] != nil
	// Until the sign-in says otherwise, its answers are secret.
	shown, known := l.secret[instance]
	return l.output[instance], active, !active || !known || shown
}
func (l *accountLoginTasks) writeInput(instance, value string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	write := l.input[instance]
	if write == nil || l.controllers[instance] == nil {
		return errors.New("Provider sign-in is not awaiting input.")
	}
	write(value + "\n")
	return nil
}
