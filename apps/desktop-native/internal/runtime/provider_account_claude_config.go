package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
)

type claudeStateFileSignature struct {
	exists         bool
	size, modified int64
}
type claudeStateSignature struct{ shared, managed claudeStateFileSignature }

// ClaudeAccountConfig synchronizes only the original shared MCP/trust fields.
// Identity files and credentials stay owned by each managed account. The account
// service resolves shared paths and verifies managed ownership before calling it.
type ClaudeAccountConfig struct {
	mu         sync.Mutex
	signatures map[string]claudeStateSignature
}

func NewClaudeAccountConfig() *ClaudeAccountConfig {
	return &ClaudeAccountConfig{signatures: map[string]claudeStateSignature{}}
}
func (s *ClaudeAccountConfig) Prepare(sharedConfig, sharedState, managedConfig string) error {
	if runtime.GOOS == "windows" {
		return errors.New("Windows managed account junction support is not implemented")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(managedConfig)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		path := filepath.Join(managedConfig, entry.Name())
		if _, err := os.Stat(path); err != nil {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	if _, err := os.Stat(sharedConfig); err == nil {
		entries, err := os.ReadDir(sharedConfig)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			switch entry.Name() {
			case ".credentials.json", ".claude.json", ".config.json", managedProviderAccountMarker:
				continue
			}
			if err := linkProviderSharedEntry(filepath.Join(sharedConfig, entry.Name()), filepath.Join(managedConfig, entry.Name())); err != nil {
				return err
			}
		}
	}
	managedState := filepath.Join(managedConfig, ".claude.json")
	signature, err := claudeAccountSignature(sharedState, managedState)
	if err != nil {
		return err
	}
	if previous, ok := s.signatures[managedState]; ok && previous == signature {
		return nil
	}
	if err := writeClaudeAccountSharedState(sharedState, managedState); err != nil {
		return err
	}
	signature, err = claudeAccountSignature(sharedState, managedState)
	if err != nil {
		return err
	}
	s.signatures[managedState] = signature
	return nil
}
func claudeAccountSignature(shared, managed string) (claudeStateSignature, error) {
	var signature claudeStateSignature
	for i, path := range []string{shared, managed} {
		info, err := accountOptionalStat(path, false)
		if err != nil {
			return signature, err
		}
		var value claudeStateFileSignature
		if info != nil {
			value = claudeStateFileSignature{true, info.Size(), info.ModTime().UnixNano()}
		}
		if i == 0 {
			signature.shared = value
		} else {
			signature.managed = value
		}
	}
	return signature, nil
}
func readClaudeStateObject(path string) map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}
func writeClaudeAccountSharedState(sharedPath, managedPath string) error {
	shared, current := readClaudeStateObject(sharedPath), readClaudeStateObject(managedPath)
	if shared == nil && current == nil {
		return nil
	}
	next := map[string]any{}
	for key, value := range current {
		next[key] = value
	}
	if value, ok := shared["mcpServers"]; ok {
		next["mcpServers"] = value
	} else {
		delete(next, "mcpServers")
	}
	if sharedProjects, ok := shared["projects"].(map[string]any); ok {
		projects := map[string]any{}
		if currentProjects, ok := next["projects"].(map[string]any); ok {
			for key, value := range currentProjects {
				projects[key] = value
			}
		}
		for path, value := range sharedProjects {
			sharedProject, ok := value.(map[string]any)
			if !ok {
				continue
			}
			project := map[string]any{}
			if currentProject, ok := projects[path].(map[string]any); ok {
				for key, value := range currentProject {
					project[key] = value
				}
			}
			for _, key := range []string{"mcpServers", "enabledMcpjsonServers", "disabledMcpjsonServers", "mcpContextUris", "hasTrustDialogAccepted"} {
				if value, ok := sharedProject[key]; ok {
					project[key] = value
				}
			}
			projects[path] = project
		}
		next["projects"] = projects
	}
	if current != nil && reflect.DeepEqual(current, next) {
		return nil
	}
	var content bytes.Buffer
	encoder := json.NewEncoder(&content)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(next); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(managedPath), filepath.Base(managedPath)+".*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	data := bytes.TrimSuffix(content.Bytes(), []byte("\n"))
	_, writeErr := temporary.Write(data)
	closeErr := temporary.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temporaryPath, managedPath)
}
