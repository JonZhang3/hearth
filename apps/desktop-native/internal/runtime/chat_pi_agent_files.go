package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const piTranscriptTailGrace = 5 * time.Second

// Some Pi extensions publish the transcript separately from their progress
// events. Bind each file to the announced native ID before projecting text.
type piAgentFile struct {
	path, owner, native string
	offset              int64
	lastActivity        time.Time
	observedSize        int64
	identity            os.FileInfo
	journal             bool
	registered          bool
}
type piAgentFiles struct {
	sync.Mutex
	files         map[string]*piAgentFile
	pendingPaths  map[string]string
	parentSession string
	parentID      string
	runs          map[string]*piAsyncRun
	directories   map[string]string
}

func (f *piAgentFiles) bind(owner, native, path string) {
	registered := native != "" && f.pendingPaths[native] != ""
	if registered {
		path = f.pendingPaths[native]
		delete(f.pendingPaths, native)
	} else if old := f.files[owner]; old != nil && old.native == native && old.registered {
		// Only another registry receipt can move a verified journal.
		return
	}
	if owner == "" || (native == "" && (f.parentSession == "" || filepath.Ext(path) != ".jsonl")) || !filepath.IsAbs(path) {
		return
	}
	if f.files == nil {
		f.files = map[string]*piAgentFile{}
	}
	if old := f.files[owner]; old == nil || old.path != path || old.native != native {
		f.files[owner] = &piAgentFile{path: path, owner: owner, native: native, lastActivity: time.Now(), registered: registered}
	} else if registered && !old.registered {
		// Recheck a header read before the extension confirmed its owner.
		old.registered, old.offset = true, 0
	}
}

func (p *chatProviderTurn) followPiAgents(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			p.piFiles.Lock()
			p.pollPiAgentFiles()
			p.piFiles.Unlock()
		}
	}
}

// A Pi extension may keep writing an announced child transcript after the CLI
// settles its parent. Transfer only the file cursors and their proven owners.
func (p *chatProviderTurn) followDetachedPiTranscripts(parent context.Context) {
	if len(p.piFiles.files) == 0 && len(p.piFiles.runs) == 0 {
		return
	}
	s := p.service
	s.mu.Lock()
	if s.closed || parent.Err() != nil {
		s.mu.Unlock()
		return
	}
	e := &chatExecution{input: c.ChatSendInput{ThreadID: p.execution.input.ThreadID}, logicalTurn: p.execution.logicalTurn,
		providerInstanceID: p.execution.providerInstanceID, providerAgents: map[string]bool{}}
	for id := range p.execution.providerAgents {
		e.providerAgents[id] = p.execution.providerAgents[id]
	}
	e.piTerminalAt, p.execution.piTerminalAt = p.execution.piTerminalAt, nil
	reader := &chatProviderTurn{service: s, execution: e, workspace: p.workspace}
	reader.piFiles.files, p.piFiles.files = p.piFiles.files, nil
	reader.piFiles.runs, p.piFiles.runs = p.piFiles.runs, nil
	reader.piFiles.parentSession = p.piFiles.parentSession
	reader.piFiles.parentID = p.piFiles.parentID
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	if s.piTranscriptReaders == nil {
		s.piTranscriptReaders = make(map[*chatExecution]context.CancelFunc)
	}
	s.piTranscriptReaders[e] = cancel
	s.piTranscriptWork.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.piTranscriptWork.Done()
		defer cancel()
		defer func() { s.mu.Lock(); delete(s.piTranscriptReaders, e); s.mu.Unlock() }()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for len(reader.piFiles.files) > 0 || len(reader.piFiles.runs) > 0 {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reader.pollPiAgentFiles()
			}
		}
	}()
}

func (p *chatProviderTurn) pollPiAgentFiles() {
	p.pollPiAgentFilesAt(time.Now())
}

func (p *chatProviderTurn) pollPiAgentFilesAt(now time.Time) {
	for owner, run := range p.piFiles.runs {
		finished := p.pollPiRun(owner, run)
		settled := p.execution.piTerminalAt[owner]
		if finished || !settled.IsZero() && now.Sub(settled) >= piTranscriptTailGrace {
			delete(p.piFiles.runs, owner)
		}
	}
	for id, file := range p.piFiles.files {
		offset, size := file.offset, file.observedSize
		if !p.readPiAgentFile(file) {
			delete(p.piFiles.files, id)
			continue
		}
		if offset != file.offset || size != file.observedSize {
			file.lastActivity = now
		}
		// Let the extension flush trailing records even after it reports completion.
		if settled := p.execution.piTerminalAt[id]; !settled.IsZero() && now.Sub(settled) >= piTranscriptTailGrace && now.Sub(file.lastActivity) >= piTranscriptTailGrace {
			delete(p.piFiles.files, id)
		}
	}
}

func (p *chatProviderTurn) readPiAgentFile(child *piAgentFile) bool {
	info, err := os.Lstat(child.path)
	if err != nil {
		return os.IsNotExist(err)
	}
	if !info.Mode().IsRegular() || child.identity != nil && !os.SameFile(info, child.identity) || info.Size() < child.offset {
		return false
	}
	child.observedSize = info.Size()
	if info.Size() == child.offset {
		return true
	}
	f, err := os.OpenFile(child.path, fileReadFlags(), 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return false
	}
	child.identity = actual
	data, err := io.ReadAll(io.NewSectionReader(f, child.offset, min(info.Size()-child.offset, 2<<20)))
	if err != nil {
		return false
	}
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		if end < 0 {
			return len(data) < 2<<20
		}
		line := data[:end]
		data = data[end+1:]
		child.offset += int64(end + 1)
		var entry struct {
			ID, Type, AgentID, Cwd, ParentSession string
			IsSidechain                           bool
			Message                               struct {
				Role, ToolCallID, ToolName string
				IsError                    bool
				Content                    json.RawMessage
			}
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry.Type == "session" {
			matchesParentID := p.piFiles.parentID != "" && entry.ParentSession == p.piFiles.parentID &&
				strings.HasSuffix(filepath.Base(child.path), "_"+entry.ID+".jsonl")
			matchesParentPath := child.native == "" && p.piFiles.parentSession != "" && sameHistoryPath(entry.ParentSession, p.piFiles.parentSession)
			// The in-process extension stores child journals under the parent's
			// tasks directory, including children launched in another worktree.
			// Its registry reports the file, while the header and filename tie
			// it to the parent and child even after the worktree is removed.
			parentTasks := filepath.Join(strings.TrimSuffix(p.piFiles.parentSession, ".jsonl"), "tasks")
			registeredChild := child.registered && matchesParentID && filepath.IsAbs(entry.Cwd) &&
				filepath.IsAbs(p.piFiles.parentSession) && sameHistoryPath(filepath.Dir(child.path), parentTasks)
			child.journal = entry.ID != "" && (registeredChild || sameHistoryPath(entry.Cwd, p.workspace) &&
				(entry.ID == child.native || matchesParentID || matchesParentPath))
			continue
		}
		childMessage := child.native != "" && entry.IsSidechain && entry.AgentID == child.native
		journalMessage := child.journal && entry.Type == "message"
		if !childMessage && !journalMessage {
			continue
		}
		if journalMessage && entry.Message.Role == "toolResult" && entry.Message.ToolCallID != "" {
			status := "done"
			if entry.Message.IsError {
				status = "failed"
			}
			u := providerAgentUpdate{transcript: true, id: child.owner, toolID: entry.Message.ToolCallID, toolTitle: entry.Message.ToolName, toolStatus: status, toolPayload: map[string]any{"content": entry.Message.Content}}
			if err := p.service.projectAgent(p.execution, "pi", u); err != nil {
				return false
			}
			continue
		}
		if entry.Message.Role != "user" && entry.Message.Role != "assistant" {
			continue
		}
		if entry.ID == "" {
			entry.ID = fmt.Sprintf("%x", sha256.Sum256(line))
		}
		var parts []map[string]any
		if json.Unmarshal(entry.Message.Content, &parts) != nil {
			var text string
			if json.Unmarshal(entry.Message.Content, &text) == nil {
				parts = []map[string]any{{"text": text}}
			}
		}
		for i, part := range parts {
			if tool := agentToolBlock(child.owner, part); tool.toolID != "" {
				tool.transcript = true
				if err := p.service.projectAgent(p.execution, "pi", tool); err != nil {
					return false
				}
				continue
			}
			body := chatProviderString(part, "text", "thinking")
			if body == "" {
				continue
			}
			u := providerAgentUpdate{transcript: true, id: child.owner, messageID: fmt.Sprintf("%s:%d", entry.ID, i), role: entry.Message.Role, body: body}
			if part["type"] == "thinking" {
				u.stream = "reasoning"
			}
			if err := p.service.projectAgent(p.execution, "pi", u); err != nil {
				return false
			}
		}
	}
	return true
}
