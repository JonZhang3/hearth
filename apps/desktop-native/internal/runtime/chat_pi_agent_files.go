package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Some Pi extensions publish the transcript separately from their progress
// events. Bind each file to the announced native ID before projecting text.
type piAgentFile struct {
	path, owner, native string
	offset              int64
	identity            os.FileInfo
	journal             bool
}
type piAgentFiles struct {
	sync.Mutex
	files map[string]*piAgentFile
}

func (f *piAgentFiles) bind(owner, native, path string) {
	if owner == "" || native == "" || !filepath.IsAbs(path) {
		return
	}
	if f.files == nil {
		f.files = map[string]*piAgentFile{}
	}
	if old := f.files[owner]; old == nil || old.path != path || old.native != native {
		f.files[owner] = &piAgentFile{path: path, owner: owner, native: native}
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

func (p *chatProviderTurn) pollPiAgentFiles() {
	for id, file := range p.piFiles.files {
		if !p.readPiAgentFile(file) {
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
			ID, Type, AgentID, Cwd string
			IsSidechain            bool
			Message                struct {
				Role    string
				Content json.RawMessage
			}
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry.Type == "session" {
			child.journal = entry.ID == child.native && sameHistoryPath(entry.Cwd, p.workspace)
			continue
		}
		childMessage := entry.IsSidechain && entry.AgentID == child.native
		journalMessage := child.journal && entry.Type == "message"
		if !childMessage && !journalMessage {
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
				if err := p.service.projectAgent(p.execution, "pi", tool); err != nil {
					return false
				}
				continue
			}
			body := chatProviderString(part, "text", "thinking")
			if body == "" {
				continue
			}
			u := providerAgentUpdate{id: child.owner, messageID: fmt.Sprintf("%s:%d", entry.ID, i), role: entry.Message.Role, body: body}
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
