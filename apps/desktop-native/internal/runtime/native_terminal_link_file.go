package runtime

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type nativeTerminalFileKey struct{ workspace, tab string }

type nativeTerminalFile struct {
	path string
	info os.FileInfo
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
	s.linkFiles[key] = nativeTerminalFile{path, info}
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
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 || !os.SameFile(info, grant.info) {
		return nil, errors.New("The Terminal file has changed")
	}
	if method == "nativeTerminal.link.system" {
		return grant.path, nil
	}
	if method == "nativeTerminal.link.preview" {
		const limit = 10 << 20
		if info.Size() > limit {
			return nil, errors.New("The image is too large to preview")
		}
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if len(data) > limit {
			return nil, errors.New("The image is too large to preview")
		}
		return data, err
	}
	return readFileContent(file, filepath.Base(grant.path))
}
