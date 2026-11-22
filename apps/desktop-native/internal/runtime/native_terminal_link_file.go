package runtime

import (
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type nativeTerminalFileKey struct{ workspace, tab string }

type nativeTerminalFile struct {
	path string
	info os.FileInfo
	chat bool
}

// Grants come from an activated terminal link, never a restored FileTab path.
func (s *NativeTerminalService) grantTerminalLinkFile(workspace, tab, path string) error {
	if tab == "" || len(tab) > 64 {
		return errors.New("Invalid Terminal file tab")
	}
	key := nativeTerminalFileKey{workspace, tab}
	prior, exists := s.linkFiles[key]
	if !exists && len(s.linkFiles) >= 128 {
		return errors.New("Too many external file tabs")
	}
	if exists && prior.path != path {
		return errors.New("Terminal file tab already owns a different file")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 || terminalLinkNeedsReveal(path) {
		return errors.New("The Terminal file is unavailable")
	}
	if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != path {
		return errors.New("The Terminal file has changed")
	}
	if s.linkFiles == nil {
		s.linkFiles = make(map[nativeTerminalFileKey]nativeTerminalFile)
	}
	s.linkFiles[key] = nativeTerminalFile{path: path, info: info}
	return nil
}

func (s *NativeTerminalService) handleTerminalLinkFile(method string, in c.NativeTerminalRequest) (any, error) {
	key := nativeTerminalFileKey{in.WorkspaceID, in.FileTabID}
	s.mu.Lock()
	grant, ok := s.linkFiles[key]
	ok = ok && grant.path == in.ExpectedPath
	if method == "nativeTerminal.link.close" && ok {
		delete(s.linkFiles, key)
	}
	s.mu.Unlock()
	if method == "nativeTerminal.link.close" {
		return nil, nil
	}
	if !ok {
		return nil, sshPromptError("TERMINAL_LINK_REOPEN", "Open this file again from its Terminal link.")
	}
	resolved, err := filepath.EvalSymlinks(grant.path)
	if err != nil || resolved != grant.path {
		return nil, errors.New("The Terminal file has changed")
	}
	file, err := os.OpenFile(grant.path, fileReadFlags(), 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || (!grant.chat && info.Mode().Perm()&0111 != 0) || !os.SameFile(info, grant.info) {
		return nil, errors.New("The Terminal file has changed")
	}
	if method == "nativeTerminal.link.system" {
		if grant.chat && (info.Mode().Perm()&0111 != 0 || terminalLinkNeedsReveal(grant.path)) {
			return nil, errors.New("This file can only be previewed")
		}
		return grant.path, nil
	}
	if method == "nativeTerminal.link.preview" {
		const limit = 50 << 20
		if info.Size() > limit {
			return nil, errors.New("The file is too large to preview")
		}
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if int64(len(data)) > limit {
			return nil, errors.New("The file is too large to preview")
		}
		return data, err
	}
	return readFileContent(file, filepath.Base(grant.path), false)
}

type chatFileTicket struct {
	workspace, requested string
	file                 nativeTerminalFile
	expires              time.Time
}

// HandleExternalChatFile accepts only local desktop requests. Inspection grants no read
// access; confirmation checks the same file identity before publishing a tab-scoped grant.
func (s *NativeTerminalService) HandleExternalChatFile(request c.Request) (any, error) {
	var in c.ExternalChatFileRequest
	if len(request.Host) != 0 || json.Unmarshal(request.Params, &in) != nil || !filepath.IsAbs(in.Path) || in.WorkspaceID == "" {
		return nil, errors.New("Invalid external file request")
	}
	if err := AssertLocalWorkspace(s.storage, in.WorkspaceID); err != nil {
		return nil, err
	}
	if request.Method == "files.external.cancel" {
		s.mu.Lock()
		if ticket, ok := s.chatFileTickets[in.Ticket]; ok && ticket.workspace == in.WorkspaceID && ticket.requested == in.Path {
			delete(s.chatFileTickets, in.Ticket)
		}
		s.mu.Unlock()
		return nil, nil
	}
	path, err := filepath.EvalSymlinks(in.Path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("External reference is not a regular file")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, entry := range s.chatFileTickets {
		if !now.Before(entry.expires) {
			delete(s.chatFileTickets, id)
		}
	}
	switch request.Method {
	case "files.external.prepare":
		if len(s.chatFileTickets) >= 128 {
			return nil, errors.New("Too many pending external file requests")
		}
		if s.chatFileTickets == nil {
			s.chatFileTickets = make(map[string]chatFileTicket)
		}
		id := uuid.NewString()
		s.chatFileTickets[id] = chatFileTicket{workspace: in.WorkspaceID, requested: in.Path, file: nativeTerminalFile{path: path, info: info, chat: true}, expires: now.Add(5 * time.Minute)}
		return c.ExternalChatFileCandidate{Path: path, Ticket: id}, nil
	case "files.external.confirm":
		entry, ok := s.chatFileTickets[in.Ticket]
		delete(s.chatFileTickets, in.Ticket)
		if !ok || entry.workspace != in.WorkspaceID || entry.requested != in.Path || entry.file.path != path || !os.SameFile(entry.file.info, info) || info.Mode() != entry.file.info.Mode() || in.FileTabID == "" || len(in.FileTabID) > 64 {
			return nil, errors.New("External file changed while awaiting authorization")
		}
		key := nativeTerminalFileKey{in.WorkspaceID, in.FileTabID}
		if prior, exists := s.linkFiles[key]; exists && prior.path != path || !exists && len(s.linkFiles) >= 128 {
			return nil, errors.New("External file tab unavailable")
		}
		if s.linkFiles == nil {
			s.linkFiles = make(map[nativeTerminalFileKey]nativeTerminalFile)
		}
		s.linkFiles[key] = entry.file
		return nil, nil
	}
	return nil, errors.New("Unknown external file action")
}
