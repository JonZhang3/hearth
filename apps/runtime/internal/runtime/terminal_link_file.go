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

type terminalFileKey struct{ worktree, tab string }

type terminalFile struct {
	path string
	info os.FileInfo
	chat bool
}

// inspectLinkFile describes the file that is at path now, for a grant to hold.
// On Windows, os.SameFile looks up which file an Lstat result describes only when
// it first compares it, by its path, and would find a replacement instead.
func inspectLinkFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !os.SameFile(info, info) {
		err = errors.New("The file cannot be identified")
	}
	return info, err
}

// Grants come from an activated terminal link, never a restored FileTab path.
func (s *TerminalService) grantTerminalLinkFile(worktree, tab, path string) error {
	if tab == "" || len(tab) > 64 {
		return errors.New("Invalid Terminal file tab")
	}
	key := terminalFileKey{worktree, tab}
	prior, exists := s.linkFiles[key]
	if !exists && len(s.linkFiles) >= 128 {
		return errors.New("Too many external file tabs")
	}
	if exists && prior.path != path {
		return errors.New("Terminal file tab already owns a different file")
	}
	info, err := inspectLinkFile(path)
	if err != nil || !info.Mode().IsRegular() || systemTargetNeedsReveal(path, info) {
		return errors.New("The Terminal file is unavailable")
	}
	if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != path {
		return errors.New("The Terminal file has changed")
	}
	if s.linkFiles == nil {
		s.linkFiles = make(map[terminalFileKey]terminalFile)
	}
	s.linkFiles[key] = terminalFile{path: path, info: info}
	return nil
}

// moveLinkFiles hands the access a view's File Tabs had in from over to the
// Worktree the view moved to.
func (s *TerminalService) moveLinkFiles(from string, view *c.ChatView) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range view.Tabs {
		key := terminalFileKey{from, item.TabIdentity().ID}
		if file, ok := s.linkFiles[key]; ok {
			delete(s.linkFiles, key)
			s.linkFiles[terminalFileKey{view.WorktreeID, key.tab}] = file
		}
	}
}

func (s *TerminalService) handleTerminalLinkFile(method string, in c.TerminalRequest) (any, error) {
	key := terminalFileKey{in.WorktreeID, in.FileTabID}
	s.mu.Lock()
	grant, ok := s.linkFiles[key]
	ok = ok && grant.path == in.ExpectedPath
	if method == "terminal.link.close" && ok {
		delete(s.linkFiles, key)
	}
	s.mu.Unlock()
	if method == "terminal.link.close" {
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
	if method == "terminal.link.system" {
		if grant.chat && systemTargetNeedsReveal(grant.path, info) {
			return nil, errors.New("This file can only be previewed")
		}
		return grant.path, nil
	}
	if method == "terminal.link.downloadChunk" {
		if !grant.chat || in.FileOffset < 0 || in.FileOffset > info.Size() || !samePreviewVersion(grant.info, info) {
			return nil, errors.New("The selected file has changed")
		}
		length := min(int64(1<<20), info.Size()-in.FileOffset)
		data := make([]byte, length)
		if _, e := file.ReadAt(data, in.FileOffset); e != nil {
			return nil, e
		}
		return data, nil
	}
	if method == "terminal.link.previewChunk" {
		baseline := in.FileBaseline
		if baseline == nil || baseline.Size == nil || baseline.Mtime == nil || *baseline.Size != info.Size() || *baseline.Mtime != fileMtime(info) {
			return nil, errors.New("The selected file has changed")
		}
		if in.FileOffset < 0 || in.FileLength <= 0 || in.FileLength > 1<<20 || in.FileOffset > info.Size()-int64(in.FileLength) {
			return nil, errors.New("Invalid preview range")
		}
		data := make([]byte, in.FileLength)
		_, err := file.ReadAt(data, in.FileOffset)
		return data, err
	}
	if method == "terminal.link.preview" {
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
	worktree, requested string
	file                terminalFile
	expires             time.Time
}

// HandleExternalChatFile accepts only local desktop requests. Inspection grants no read
// access; confirmation checks the same file identity before publishing a tab-scoped grant.
func (s *TerminalService) HandleExternalChatFile(request c.Request) (any, error) {
	var in c.ExternalChatFileRequest
	if len(request.Host) != 0 || json.Unmarshal(request.Params, &in) != nil || !filepath.IsAbs(in.Path) || in.WorktreeID == "" {
		return nil, errors.New("Invalid external file request")
	}
	if err := AssertLocalWorktree(s.storage, in.WorktreeID); err != nil {
		return nil, err
	}
	if request.Method == "files.external.cancel" {
		s.mu.Lock()
		if ticket, ok := s.chatFileTickets[in.Ticket]; ok && ticket.worktree == in.WorktreeID && ticket.requested == in.Path {
			delete(s.chatFileTickets, in.Ticket)
		}
		s.mu.Unlock()
		return nil, nil
	}
	// Hearth inspects a path to show its link, before the user chose it. Looking up
	// a network path would contact its server and could send the user's sign-in there.
	if request.Method == "files.external.inspect" && !terminalLocalPath(in.Path) {
		return nil, errors.New("A network path is not inspected")
	}
	path, err := filepath.EvalSymlinks(in.Path)
	if err != nil {
		return nil, err
	}
	info, err := inspectLinkFile(path)
	if err != nil {
		return nil, err
	}
	kind := "file"
	if info.IsDir() {
		kind = "directory"
		if systemTargetNeedsReveal(path, info) {
			kind = "reveal"
		}
	} else if !info.Mode().IsRegular() {
		return nil, &c.RuntimeError{Code: "FILE_KIND_UNSUPPORTED", Message: "The path is neither a file nor a folder"}
	}
	// Hearth reads nothing in a folder, so it needs no grant.
	if request.Method == "files.external.inspect" || request.Method == "files.external.prepare" && kind != "file" {
		return c.ExternalChatFileCandidate{Path: path, Kind: kind}, nil
	}
	if kind != "file" {
		return nil, errors.New("External file changed while awaiting authorization")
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
		s.chatFileTickets[id] = chatFileTicket{worktree: in.WorktreeID, requested: in.Path, file: terminalFile{path: path, info: info, chat: true}, expires: now.Add(5 * time.Minute)}
		return c.ExternalChatFileCandidate{Path: path, Kind: kind, Ticket: id}, nil
	case "files.external.confirm":
		entry, ok := s.chatFileTickets[in.Ticket]
		delete(s.chatFileTickets, in.Ticket)
		if !ok || entry.worktree != in.WorktreeID || entry.requested != in.Path || entry.file.path != path || !os.SameFile(entry.file.info, info) || info.Mode() != entry.file.info.Mode() || in.FileTabID == "" || len(in.FileTabID) > 64 {
			return nil, errors.New("External file changed while awaiting authorization")
		}
		key := terminalFileKey{in.WorktreeID, in.FileTabID}
		if prior, exists := s.linkFiles[key]; exists && prior.path != path || !exists && len(s.linkFiles) >= 128 {
			return nil, errors.New("External file tab unavailable")
		}
		if s.linkFiles == nil {
			s.linkFiles = make(map[terminalFileKey]terminalFile)
		}
		s.linkFiles[key] = entry.file
		return nil, nil
	}
	return nil, errors.New("Unknown external file action")
}
