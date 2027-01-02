package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/internal/contracts"
)

// ThreadOptions describe execution choices already resolved by the Runtime.
// The session owner must validate Worktree ownership before calling this layer.
type ThreadOptions struct {
	CWD                              string
	ResumeID                         string
	ForkID, BeforeTurnID, LastTurnID string
	Ephemeral                        bool
	RuntimeMode                      string
	Selection                        *contracts.ModelSelection
	// Config adds this thread's own settings, such as its MCP servers, as
	// dotted override keys. A shared app-server gives each thread its own.
	Config                map[string]any
	DeveloperInstructions string
	// StandardTier is the service tier of a thread without Fast.
	StandardTier string
	// Tools are client-implemented tools a new thread offers, grouped so
	// their names cannot collide with Codex's own. Codex stores them with
	// the thread, so resumed and forked threads keep them.
	Tools []DynamicToolNamespace
	// SkillsFolder holds Skills that only a new thread gets. Codex keeps the
	// folder with the thread, its forks included, and reads what is added later.
	SkillsFolder string
}

// DynamicToolNamespace groups function tools the client answers through
// item/tool/call, which names the namespace and the tool.
type DynamicToolNamespace struct {
	Name, Description string
	Tools             []DynamicTool
}

// DynamicTool is one function tool of a DynamicToolNamespace.
type DynamicTool struct {
	Name        string
	Description string
	InputSchema map[string]any
}

func dynamicToolSpecs(namespaces []DynamicToolNamespace) []map[string]any {
	specs := make([]map[string]any, 0, len(namespaces))
	for _, namespace := range namespaces {
		tools := make([]map[string]any, 0, len(namespace.Tools))
		for _, tool := range namespace.Tools {
			tools = append(tools, map[string]any{"type": "function", "name": tool.Name, "description": tool.Description, "inputSchema": tool.InputSchema})
		}
		specs = append(specs, map[string]any{"type": "namespace", "name": namespace.Name, "description": namespace.Description, "tools": tools})
	}
	return specs
}

type ThreadResult struct {
	Thread struct {
		ID   string  `json:"id"`
		CWD  string  `json:"cwd"`
		Name *string `json:"name"`
		// Path is the thread's transcript on disk; empty for an ephemeral
		// thread or a Codex version that does not report it.
		Path string `json:"path"`
	} `json:"thread"`
	Model string `json:"model"`
	// SkillsFolder is that of the options, if Codex took it.
	SkillsFolder string `json:"-"`
}

type TurnResult struct {
	Turn struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"turn"`
}

// TurnInput preserves native input ordering; images are already resolved into
// data URLs by the attachment owner. This layer does not read arbitrary paths.
type TurnInput struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
}

type TurnOptions struct {
	ThreadID        string
	RuntimeMode     string
	Selection       *contracts.ModelSelection
	InteractionMode string
	// StandardTier is the service tier of a turn without Fast. Codex keeps the
	// tier of the last turn, so turning Fast off has to name another.
	StandardTier string
	// Folders are absolute directories beside the thread's own that the turn may write to.
	Folders []string
	Input   []TurnInput
}

// permissionParams maps a permission mode to the parameters of a turn, which name the
// writable folders beside the thread's own, or to those of a thread.
func permissionParams(mode string, turn bool, folders []string) (map[string]any, error) {
	params := map[string]any{"approvalPolicy": "on-request", "approvalsReviewer": "user"}
	sandbox := "workspace-write"
	policy := map[string]any{"type": "workspaceWrite", "writableRoots": append([]string{}, folders...), "networkAccess": false, "excludeTmpdirEnvVar": false, "excludeSlashTmp": false}
	switch mode {
	case "provider-default", "codex-default":
	case "read-only-generation":
		params["approvalPolicy"] = "never"
		sandbox = "read-only"
		policy = map[string]any{"type": "readOnly"}
	case "codex-auto-review":
		params["approvalsReviewer"] = "auto_review"
	case "codex-full-access":
		params["approvalPolicy"] = "never"
		sandbox = "danger-full-access"
		policy = map[string]any{"type": "dangerFullAccess"}
	default:
		return nil, errors.New("unsupported Codex permission mode")
	}
	if turn {
		params["sandboxPolicy"] = policy
	} else {
		params["sandbox"] = sandbox
	}
	return params, nil
}

func selectionParams(params map[string]any, selection *contracts.ModelSelection, standardTier string) error {
	if selection == nil {
		return nil
	}
	if selection.Model == "" {
		return errors.New("Codex model selection has no model")
	}
	params["model"] = selection.Model
	if effort, _ := selection.Options["reasoningEffort"].(string); effort != "" {
		params["effort"] = effort
	}
	tier, _ := selection.Options["fastMode"].(string)
	if tier = cmp.Or(tier, standardTier); tier != "" {
		params["serviceTier"] = tier
	}
	return nil
}

// OpenThread creates or resumes a Provider thread without starting model work.
func (c *Client) OpenThread(ctx context.Context, options ThreadOptions) (ThreadResult, error) {
	var result ThreadResult
	if !filepath.IsAbs(options.CWD) {
		return result, errors.New("absolute Worktree directory required")
	}
	if options.ForkID != "" && ((options.BeforeTurnID == "") == (options.LastTurnID == "") || options.ResumeID != "" || options.Ephemeral) {
		return result, errors.New("invalid Codex fork boundary")
	}
	if options.Ephemeral && options.ResumeID != "" {
		return result, errors.New("ephemeral threads cannot resume persisted history")
	}
	params, err := permissionParams(options.RuntimeMode, false, nil)
	if err != nil {
		return result, err
	}
	if err := selectionParams(params, options.Selection, options.StandardTier); err != nil {
		return result, err
	}
	params["cwd"] = options.CWD
	if options.Ephemeral {
		params["ephemeral"] = true
	}
	config := map[string]any{"tools.update_plan.enabled": true}
	// ThreadStart/Resume do not accept the turn-level effort field.
	if effort, ok := params["effort"]; ok {
		config["model_reasoning_effort"] = effort
		delete(params, "effort")
	}
	maps.Copy(config, options.Config)
	params["config"] = config
	if options.DeveloperInstructions != "" {
		params["developerInstructions"] = options.DeveloperInstructions
	}
	method := "thread/start"
	if options.ForkID != "" {
		method = "thread/fork"
		params["threadId"] = options.ForkID
		if options.LastTurnID != "" {
			params["lastTurnId"] = options.LastTurnID
		} else {
			params["beforeTurnId"] = options.BeforeTurnID
		}
		params["excludeTurns"] = true
	} else if options.ResumeID != "" {
		method = "thread/resume"
		params["threadId"] = options.ResumeID
		params["excludeTurns"] = true
	} else if len(options.Tools) > 0 {
		params["dynamicTools"] = dynamicToolSpecs(options.Tools)
	}
	const skills = "selectedCapabilityRoots"
	if method == "thread/start" && options.SkillsFolder != "" {
		params[skills] = []map[string]any{{"id": "hearthmate", "location": map[string]string{"type": "environment", "environmentId": "local", "path": options.SkillsFolder}}}
		result.SkillsFolder = options.SkillsFolder
	}
	err = c.Request(ctx, method, params, &result)
	var refused *RPCError
	if result.SkillsFolder != "" && errors.As(err, &refused) {
		// The field is experimental. A thread without it is better than none.
		delete(params, skills)
		result.SkillsFolder = ""
		err = c.Request(ctx, method, params, &result)
	}
	if err != nil {
		return result, err
	}
	if result.Thread.ID == "" || options.ForkID != "" && result.Thread.ID == options.ForkID || options.ResumeID != "" && result.Thread.ID != options.ResumeID {
		return ThreadResult{}, errors.New("Codex returned an invalid thread identity")
	}
	return result, nil
}

// SideForkOptions forks a side conversation from a thread's latest position.
type SideForkOptions struct {
	ThreadID, CWD, RuntimeMode string
	Selection                  *contracts.ModelSelection
	// Config adds the fork's own settings, as ThreadOptions.Config does.
	Config map[string]any
	// Policy supplies developer instructions. Boundary marks the end of inherited history.
	Policy, Boundary string
}

// ForkSide creates an attached persistent fork in the app-server that owns the source.
func (c *Client) ForkSide(ctx context.Context, options SideForkOptions) (ThreadResult, error) {
	var result ThreadResult
	if !filepath.IsAbs(options.CWD) || options.ThreadID == "" {
		return result, errors.New("invalid Codex side fork")
	}
	params, err := permissionParams(options.RuntimeMode, false, nil)
	if err != nil {
		return result, err
	}
	if err := selectionParams(params, options.Selection, ""); err != nil {
		return result, err
	}
	config := map[string]any{"tools.update_plan.enabled": true}
	if effort, ok := params["effort"]; ok {
		config["model_reasoning_effort"] = effort
		delete(params, "effort")
	}
	maps.Copy(config, options.Config)
	params["config"] = config
	params["cwd"], params["threadId"], params["attachToSource"], params["excludeTurns"] = options.CWD, options.ThreadID, true, true
	params["developerInstructions"] = options.Policy
	if err := c.Request(ctx, "thread/fork", params, &result); err != nil {
		return result, err
	}
	if result.Thread.ID == "" || result.Thread.ID == options.ThreadID {
		return ThreadResult{}, errors.New("Codex returned an invalid side fork")
	}
	if err := c.AddHistory(ctx, result.Thread.ID, []HistoryMessage{{Role: "user", Text: options.Boundary}}); err != nil {
		return ThreadResult{}, err
	}
	return result, nil
}

// HistoryMessage is a message of a conversation. Role is "user", "assistant", or
// "developer" for words that only the model reads.
type HistoryMessage struct{ Role, Text string }

// AddHistory puts messages at the end of a loaded thread's history without
// starting a turn. An *RPCError means that Codex took none of them; after any
// other error it may have.
func (c *Client) AddHistory(ctx context.Context, thread string, messages []HistoryMessage) error {
	items := make([]map[string]any, len(messages))
	for i, message := range messages {
		kind := "input_text"
		if message.Role == "assistant" {
			kind = "output_text"
		}
		items[i] = map[string]any{"type": "message", "role": message.Role, "content": []map[string]string{{"type": kind, "text": message.Text}}}
	}
	return c.Request(ctx, "thread/inject_items", map[string]any{"threadId": thread, "items": items}, nil)
}

// StartTurn submits one already-authorized turn. Persistence, queue ownership,
// notification correlation, and cancellation during submission belong to Runtime.
func (c *Client) StartTurn(ctx context.Context, options TurnOptions) (TurnResult, error) {
	var result TurnResult
	if options.ThreadID == "" || len(options.Input) == 0 {
		return result, errors.New("thread identity and input required")
	}
	for _, input := range options.Input {
		valid := false
		switch input.Type {
		case "text":
			valid = input.Text != "" && input.URL == "" && input.Name == "" && input.Path == ""
		case "image":
			valid = input.URL != "" && input.Text == "" && input.Name == "" && input.Path == ""
		case "skill":
			valid = input.Name != "" && input.Path != "" && input.Text == "" && input.URL == ""
		}
		if !valid {
			return result, errors.New("invalid Codex turn input")
		}
	}
	params, err := permissionParams(options.RuntimeMode, true, options.Folders)
	if err != nil {
		return result, err
	}
	if err := selectionParams(params, options.Selection, options.StandardTier); err != nil {
		return result, err
	}
	if options.InteractionMode != "" {
		if options.InteractionMode != "plan" && options.InteractionMode != "default" {
			return result, errors.New("unsupported Codex interaction mode")
		}
		if options.Selection == nil {
			return result, errors.New("collaboration mode requires the effective model")
		}
		params["collaborationMode"] = map[string]any{"mode": options.InteractionMode, "settings": map[string]any{"model": options.Selection.Model, "reasoning_effort": params["effort"], "developer_instructions": nil}}
	}
	params["threadId"] = options.ThreadID
	params["input"] = options.Input
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// Other Chats share this process, so stopping a turn before Codex answers
	// waits for its identity and interrupts exactly that turn.
	start := c.watchStart(options.ThreadID)
	defer c.forgetStart(options.ThreadID, start)
	request, abandon := context.WithCancel(context.WithoutCancel(ctx))
	defer abandon()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(c.stopGrace, abandon) })()
	if err := c.Request(request, "turn/start", params, &result); err != nil {
		// A malformed or lost response cannot establish whether the server
		// started work. Retire this owned process before returning; retrying
		// on the same session could otherwise duplicate an untracked action.
		var rejected *RPCError
		if !errors.As(err, &rejected) {
			c.retire(err)
		}
		return result, err
	}
	if result.Turn.ID == "" {
		err := errors.New("Codex returned no turn identity")
		c.retire(err)
		return TurnResult{}, err
	}
	if err := ctx.Err(); err != nil {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.stopGrace)
		defer cancel()
		failure := interruptStarted(stop, c.InterruptTurn, options.ThreadID, result.Turn.ID, func() bool { return c.startEnded(start, result.Turn.ID) })
		// A refusal comes from a working process, which the other Chats keep.
		var rejected *RPCError
		switch {
		case errors.Is(failure, ErrTurnNotStopped):
			return TurnResult{}, failure
		case failure != nil && !errors.As(failure, &rejected):
			c.retire(failure)
		}
		return TurnResult{}, err
	}
	return result, nil
}

// turnStopGrace is how long Codex may take to answer for a turn being stopped.
const turnStopGrace = 10 * time.Second

// turnStopPursuit is how long a turn that could not be stopped in time is
// still interrupted, should Codex begin to run it after all.
const turnStopPursuit = 5 * time.Minute

// ErrTurnNotStopped reports a turn Codex accepted but has not begun to run, and
// so refused to interrupt. Its interruption is still pursued.
var ErrTurnNotStopped = errors.New("Codex has not confirmed that the turn stopped, so it may still run")

// turnStart collects the turns of a thread that end while the response naming
// the started one is still on its way.
type turnStart struct{ ended map[string]bool }

func (c *Client) watchStart(thread string) *turnStart {
	start := &turnStart{ended: map[string]bool{}}
	c.mu.Lock()
	c.starting[thread] = start
	c.mu.Unlock()
	return start
}

func (c *Client) forgetStart(thread string, start *turnStart) {
	c.mu.Lock()
	if c.starting[thread] == start {
		delete(c.starting, thread)
	}
	c.mu.Unlock()
}

func (c *Client) startEnded(start *turnStart, turn string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return start.ended[turn]
}

func (c *Client) observeTurn(message Message) {
	if message.Method != "turn/completed" {
		return
	}
	var params struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(message.Params, &params) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if start := c.starting[params.ThreadID]; start != nil {
		start.ended[params.Turn.ID] = true
	}
}

// interruptStarted interrupts a turn Codex has acknowledged. Codex can answer
// turn/start before the turn runs and refuses to interrupt it until it does,
// so a refusal is repeated until the turn runs or has ended. If ctx ends first,
// the attempts go on without the caller, who must not report the turn stopped.
func interruptStarted(ctx context.Context, interrupt func(context.Context, string, string) error, thread, turn string, ended func() bool) error {
	err := interruptOnceRunning(ctx, 50*time.Millisecond, interrupt, thread, turn, ended)
	if errors.Is(err, ErrTurnNotStopped) {
		go func() {
			pursuit, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnStopPursuit)
			defer cancel()
			if err := interruptOnceRunning(pursuit, 200*time.Millisecond, interrupt, thread, turn, ended); err != nil {
				log.Printf("Codex turn %s was never confirmed stopped: %v", turn, err)
			}
		}()
	}
	return err
}

func interruptOnceRunning(ctx context.Context, pause time.Duration, interrupt func(context.Context, string, string) error, thread, turn string, ended func() bool) error {
	refused := false
	for {
		err := interrupt(ctx, thread, turn)
		var rejected *RPCError
		if err == nil || ended() {
			return nil
		}
		if !errors.As(err, &rejected) || !strings.Contains(strings.ToLower(rejected.Message), "no active turn") {
			if refused && ctx.Err() != nil {
				return ErrTurnNotStopped
			}
			return err
		}
		refused = true
		select {
		case <-ctx.Done():
			return ErrTurnNotStopped
		case <-time.After(pause):
		}
	}
}

// EndBackgroundCommands ends the commands a thread runs in the background. They
// outlive its turns, also when a turn is interrupted.
func (c *Client) EndBackgroundCommands(ctx context.Context, threadID string) error {
	return c.Request(ctx, "thread/backgroundTerminals/clean", map[string]string{"threadId": threadID}, nil)
}

// InterruptTurn targets the exact Provider turn, never the most recently visible Chat.
func (c *Client) InterruptTurn(ctx context.Context, threadID, turnID string) error {
	if threadID == "" || turnID == "" {
		return errors.New("thread and turn identity required")
	}
	return c.Request(ctx, "turn/interrupt", map[string]string{"threadId": threadID, "turnId": turnID}, nil)
}
