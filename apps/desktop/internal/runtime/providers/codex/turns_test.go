package codex

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/internal/contracts"
)

func receivedParams(t *testing.T, c *Client) map[string]any {
	t.Helper()
	select {
	case message := <-c.Events():
		var value map[string]any
		if message.Method != "fixture/request" {
			t.Fatalf("unexpected event: %s", message.Method)
		}
		if err := json.Unmarshal(message.Params, &value); err != nil {
			t.Fatal(err)
		}
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("request was not delivered")
		return nil
	}
}

// Changing access modes must not silently retain full access or automatic
// approval from an earlier turn; stopping must target the originating turn.
func TestTurnExecutionChoicesAndInterruptIdentity(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	selection := &contracts.ModelSelection{Model: "fixture-model", Options: map[string]any{"reasoningEffort": "high", "fastMode": "priority"}}
	for _, mode := range []string{"codex-full-access", "codex-auto-review", "codex-default", "provider-default"} {
		opened, err := client.OpenThread(ctx, ThreadOptions{CWD: t.TempDir(), RuntimeMode: mode, Selection: selection})
		if err != nil {
			t.Fatal(err)
		}
		openParams := receivedParams(t, client)
		if openParams["config"].(map[string]any)["model_reasoning_effort"] != "high" {
			t.Fatal("thread lost selected reasoning effort")
		}
		started, err := client.StartTurn(ctx, TurnOptions{ThreadID: opened.Thread.ID, RuntimeMode: mode, Selection: selection, InteractionMode: "plan", Input: []TurnInput{{Type: "text", Text: "owned input"}, {Type: "image", URL: "data:image/png;base64,AA=="}}})
		if err != nil {
			t.Fatal(err)
		}
		params := receivedParams(t, client)
		approval, sandbox, reviewer := "on-request", "workspaceWrite", "user"
		if mode == "codex-full-access" {
			approval, sandbox = "never", "dangerFullAccess"
		}
		if mode == "codex-auto-review" {
			reviewer = "auto_review"
		}
		policy := params["sandboxPolicy"].(map[string]any)
		if params["approvalPolicy"] != approval || params["approvalsReviewer"] != reviewer || policy["type"] != sandbox {
			t.Fatalf("changed access mode leaked prior authority: %v", params)
		}
		if sandbox == "workspaceWrite" && policy["networkAccess"] != false {
			t.Fatal("default mode gained network access")
		}
		collaboration := params["collaborationMode"].(map[string]any)
		settings := collaboration["settings"].(map[string]any)
		if settings["model"] != selection.Model || settings["reasoning_effort"] != "high" || params["serviceTier"] != "priority" {
			t.Fatal("plan turn used different execution settings")
		}
		if err := client.InterruptTurn(ctx, opened.Thread.ID, started.Turn.ID); err != nil {
			t.Fatal(err)
		}
		interrupted := receivedParams(t, client)
		if interrupted["threadId"] != opened.Thread.ID || interrupted["turnId"] != started.Turn.ID {
			t.Fatal("interrupted another turn")
		}
	}
}

// A resumed session cannot bind another Provider thread, and invalid access
// choices must fail before any command reaches the Provider.
func TestResumeIdentityAndInvalidExecutionChoices(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	options := ThreadOptions{CWD: t.TempDir(), RuntimeMode: "codex-default", ResumeID: "owned-thread"}
	result, err := client.OpenThread(ctx, options)
	if err != nil || result.Thread.ID != options.ResumeID {
		t.Fatalf("resume: %v %v", result, err)
	}
	receivedParams(t, client)
	options.ResumeID = "wrong-result"
	if _, err := client.OpenThread(ctx, options); err == nil {
		t.Fatal("foreign resume accepted")
	}
	receivedParams(t, client)
	options.RuntimeMode = "unknown"
	if _, err := client.OpenThread(ctx, options); err == nil {
		t.Fatal("unknown permission mode executed")
	}
	if _, err := client.StartTurn(ctx, TurnOptions{ThreadID: "owned", RuntimeMode: "codex-default", InteractionMode: "plan", Input: []TurnInput{{Type: "text", Text: "hi"}}}); err == nil {
		t.Fatal("plan silently selected another model")
	}
	if err := client.InterruptTurn(ctx, "owned", ""); err == nil {
		t.Fatal("untargeted stop accepted")
	}
	select {
	case message := <-client.Events():
		t.Fatalf("invalid operation was sent: %v", message)
	default:
	}
}

// Chats share an app-server, so stopping a turn Codex has not acknowledged yet
// must interrupt that turn and leave the other Chats' process running. Codex
// refuses to interrupt a turn it acknowledged but has not begun to run.
func TestCanceledSubmissionStopsOnlyItsTurn(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := client.StartTurn(ctx, TurnOptions{ThreadID: "late-start", RuntimeMode: "codex-default", Input: []TurnInput{{Type: "text", Text: "work"}}})
		result <- err
	}()
	receivedParams(t, client)
	cancel()
	live, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := client.Notify(live, "fixture/release-turn", nil); err != nil {
		t.Fatal(err)
	}
	for range 2 { // The first interrupt is refused.
		if stopped := receivedParams(t, client); stopped["threadId"] != "late-start" || stopped["turnId"] != "owned-turn" {
			t.Fatalf("canceled submission interrupted %v", stopped)
		}
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled submission reported %v", err)
	}
	if _, err := client.OpenThread(live, ThreadOptions{CWD: t.TempDir(), RuntimeMode: "codex-default"}); err != nil {
		t.Fatalf("stopping one Chat ended the shared app-server: %v", err)
	}
}

// A stop that Codex never answers must not leave an untracked tool running, and
// must not close another account's Provider process.
func TestCanceledSubmissionRetiresOnlyOwningProcess(t *testing.T) {
	client := fixture(t)
	client.stopGrace = 200 * time.Millisecond
	other := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := client.StartTurn(ctx, TurnOptions{ThreadID: "unacknowledged", RuntimeMode: "codex-default", Input: []TurnInput{{Type: "text", Text: "work"}}})
		result <- err
	}()
	receivedParams(t, client)
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("canceled submission reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled submission retained unknown execution")
	}
	select {
	case <-client.Done():
	default:
		t.Fatal("unacknowledged turn still has a live process")
	}
	ctx2, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if _, err := other.OpenThread(ctx2, ThreadOptions{CWD: t.TempDir(), RuntimeMode: "codex-default"}); err != nil {
		t.Fatalf("stop affected another Chat: %v", err)
	}
	receivedParams(t, other)
}

// A successful but malformed reply is an unknown execution outcome. An explicit
// RPC rejection is different: the rejected action does not require session loss.
func TestTurnAcknowledgementControlsProcessReuse(t *testing.T) {
	for _, thread := range []string{"no-turn-id", "rejected"} {
		t.Run(thread, func(t *testing.T) {
			client := fixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err := client.StartTurn(ctx, TurnOptions{ThreadID: thread, RuntimeMode: "codex-default", Input: []TurnInput{{Type: "text", Text: "work"}}})
			if err == nil {
				t.Fatal("invalid submission reported success")
			}
			receivedParams(t, client)
			if thread == "no-turn-id" {
				select {
				case <-client.Done():
				default:
					t.Fatal("untracked action remained live")
				}
			} else {
				if _, err := client.OpenThread(ctx, ThreadOptions{CWD: t.TempDir(), RuntimeMode: "codex-default"}); err != nil {
					t.Fatalf("rejection destroyed reusable session: %v", err)
				}
				receivedParams(t, client)
			}
		})
	}
}
