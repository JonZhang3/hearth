package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("HEARTH_CODEX_FIXTURE") == "1" && len(os.Args) > 1 && os.Args[1] == "app-server" {
		runFixture()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func runFixture() {
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	var accountResponse = json.RawMessage(`{}`)
	var discoveryMode string
	var pendingModel, pendingAccount *Message
	completePair := func() {
		if pendingModel == nil || pendingAccount == nil {
			return
		}
		encoder.Encode(Message{ID: pendingModel.ID, Result: json.RawMessage(`{"data":[{"id":"paired-model"}]}`)})
		encoder.Encode(Message{ID: pendingAccount.ID, Result: accountResponse})
		pendingModel = nil
		pendingAccount = nil
	}

	var delayed *Message
	var delayedTurn *Message
	for scanner.Scan() {
		var message Message
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			os.Exit(2)
		}
		switch message.Method {
		case "fixture/account":
			accountResponse = append(json.RawMessage{}, message.Params...)
			encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "fixture/discovery":
			json.Unmarshal(message.Params, &discoveryMode)
			pendingModel = nil
			pendingAccount = nil
			encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "model/list":
			switch discoveryMode {
			case "paired":
				copy := message
				pendingModel = &copy
				completePair()
			case "slow-model", "hang":
			case "failed-model":
				encoder.Encode(Message{ID: message.ID, Error: &RPCError{Code: -32000, Message: "catalog unavailable"}})
			default:
				encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{"data":[{"id":"live-model"}]}`)})
			}
		case "account/read":
			switch discoveryMode {
			case "paired":
				copy := message
				pendingAccount = &copy
				completePair()
			case "slow-account", "hang":
			default:
				encoder.Encode(Message{ID: message.ID, Result: accountResponse})
			}

		case "thread/start", "thread/resume", "turn/start", "turn/interrupt":
			encoder.Encode(Message{Method: "fixture/request", Params: message.Params})
			result := json.RawMessage(`{}`)
			switch message.Method {
			case "thread/start":
				result = json.RawMessage(`{"thread":{"id":"new-thread"},"model":"fixture-model"}`)
			case "thread/resume":
				var params struct {
					ThreadID string `json:"threadId"`
				}
				json.Unmarshal(message.Params, &params)
				if params.ThreadID == "wrong-result" {
					params.ThreadID = "foreign-thread"
				}
				result, _ = json.Marshal(map[string]any{"thread": map[string]string{"id": params.ThreadID}})
			case "turn/start":
				var params struct {
					ThreadID string `json:"threadId"`
				}
				json.Unmarshal(message.Params, &params)
				if params.ThreadID == "early-complete" {
					encoder.Encode(Message{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"early-complete","turn":{"id":"owned-turn","status":"completed"}}`)})
					copy := message
					delayedTurn = &copy
					continue
				}
				if params.ThreadID == "unacknowledged" {
					continue
				}
				if params.ThreadID == "no-turn-id" {
					encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{"turn":{}}`)})
					continue
				}
				if params.ThreadID == "rejected" {
					encoder.Encode(Message{ID: message.ID, Error: &RPCError{Code: -32602, Message: "invalid turn"}})
					continue
				}
				result = json.RawMessage(`{"turn":{"id":"owned-turn","status":"inProgress"}}`)
			}
			encoder.Encode(Message{ID: message.ID, Result: result})
		case "fixture/release-turn":
			if delayedTurn != nil {
				encoder.Encode(Message{ID: delayedTurn.ID, Result: json.RawMessage(`{"turn":{"id":"owned-turn","status":"inProgress"}}`)})
				delayedTurn = nil
			}
		case "fixture/approval":
			var request Message
			if json.Unmarshal(message.Params, &request) != nil {
				os.Exit(4)
			}
			encoder.Encode(request)
			encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "fixture/complete":
			encoder.Encode(Message{Method: "turn/completed", Params: message.Params})
			encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
		case "initialize":
			encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`{}`)})
			encoder.Encode(Message{Method: "thread/status/changed", Params: json.RawMessage(`{"threadId":"owned"}`)})
			encoder.Encode(Message{ID: json.RawMessage(`"approval"`), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"threadId":"owned"}`)})
		case "first":
			copy := message
			delayed = &copy
			encoder.Encode(Message{Method: "first/received"})
		case "second":
			encoder.Encode(Message{ID: message.ID, Result: json.RawMessage(`"second"`)})
			if delayed != nil {
				encoder.Encode(Message{ID: delayed.ID, Result: json.RawMessage(`"first"`)})
			}
		case "hold":
			encoder.Encode(Message{Method: "hold/received"})
		case "":
			if len(message.ID) > 0 {
				encoder.Encode(Message{Method: "approval/received", Params: message.Result})
			}
		}
	}
}
func fixture(t *testing.T) *Client {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(binary, t.TempDir(), append(os.Environ(), "HEARTH_CODEX_FIXTURE=1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

// A Provider approval must retain its original process/request owner, and
// out-of-order responses must return to the correct caller rather than another Chat.
func TestBidirectionalOwnershipAndCorrelation(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	var approval Message
	for range 2 {
		select {
		case event := <-client.Events():
			if len(event.ID) > 0 {
				approval = event
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if approval.Method != "item/commandExecution/requestApproval" {
		t.Fatal("approval lost")
	}
	if err := client.Respond(ctx, json.RawMessage(`"other-process"`), map[string]string{"decision": "accept"}, nil); err == nil {
		t.Fatal("foreign approval accepted")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := client.Respond(canceled, approval.ID, map[string]string{"decision": "decline"}, nil); err == nil {
		t.Fatal("canceled response sent")
	}
	if err := client.Respond(ctx, approval.ID, map[string]string{"decision": "decline"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Respond(ctx, approval.ID, map[string]string{"decision": "accept"}, nil); err == nil {
		t.Fatal("approval answered twice")
	}
	select {
	case event := <-client.Events():
		if string(event.Params) != `{"decision":"decline"}` {
			t.Fatal("wrong approval decision delivered")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	first := make(chan error, 1)
	go func() {
		var value string
		err := client.Request(ctx, "first", nil, &value)
		if err == nil && value != "first" {
			err = &RPCError{Message: "wrong first reply"}
		}
		first <- err
	}()
	select {
	case event := <-client.Events():
		if event.Method != "first/received" {
			t.Fatal("first request not received")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var second string
	if err := client.Request(ctx, "second", nil, &second); err != nil || second != "second" {
		t.Fatalf("second: %s %v", second, err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	client.Close()
	select {
	case <-client.Done():
	default:
		t.Fatal("Codex process survived close")
	}
}

// Closing a Provider process must fail outstanding calls, never report their
// unfinished operation as accepted or leave the owning Chat waiting forever.
func TestCloseFailsOutstandingRequest(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- client.Request(ctx, "hold", nil, nil) }()
	select {
	case event := <-client.Events():
		if event.Method != "hold/received" {
			t.Fatal("request not accepted by fixture")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client.Close()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("unfinished operation reported success")
		}
	case <-ctx.Done():
		t.Fatal("request stranded after close")
	}
}
