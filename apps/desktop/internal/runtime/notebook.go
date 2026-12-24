package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

type notebookOutput struct {
	data      bytes.Buffer
	truncated bool
}

func (b *notebookOutput) Write(p []byte) (int, error) {
	const limit = 1 << 20
	remaining := limit - b.data.Len()
	if len(p) > remaining {
		b.truncated = true
	}
	if remaining > 0 {
		_, _ = b.data.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

func (b *notebookOutput) String() string {
	if b.truncated {
		return strings.ToValidUTF8(b.data.String(), "�") + "\n[output truncated]\n"
	}
	return b.data.String()
}

// Execute only the saved revision confirmed in the owning notebook tab.
func (f *FileService) runNotebookCell(ctx context.Context, p c.FileRequest) (*c.NotebookRunResult, error) {
	if !strings.EqualFold(filepath.Ext(p.RelativePath), ".ipynb") {
		return nil, errors.New("Expected a notebook")
	}
	target, err := f.Target(p.WorktreeID, p.RelativePath, "open")
	if err != nil {
		return nil, err
	}
	read, err := f.Read(p.WorktreeID, p.RelativePath)
	if err != nil {
		return nil, err
	}
	if read.Kind != "text" || read.ETag != p.ETag {
		return nil, errors.New("Notebook changed before execution")
	}
	doc, err := core.ParseNotebook(read.Content)
	if err != nil {
		return nil, err
	}
	source, err := doc.PythonThrough(p.CellID)
	if err != nil {
		return nil, err
	}
	candidates := []string{strings.TrimSpace(os.Getenv("HEARTH_NOTEBOOK_PYTHON"))}
	if runtime.GOOS == "windows" {
		candidates = append(candidates, "py")
	}
	candidates = append(candidates, "python3", "python")
	runCtx, cancel := context.WithTimeout(ctx, c.NotebookRunTimeout)
	defer cancel()
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		binary, err := exec.LookPath(candidate)
		if err != nil || storePlaceholder(binary) {
			continue
		}
		const runner = "import json, sys\np = json.load(sys.stdin)\nns = {\"__name__\": \"__main__\"}\nexec(p[\"preamble\"], ns)\nexec(p[\"code\"], ns)"
		args := []string{"-u", "-X", "utf8", "-c", runner}
		if candidate == "py" {
			args = append([]string{"-3"}, args...)
		}
		cmd := exec.CommandContext(runCtx, binary, args...)
		cmd.Dir = filepath.Dir(target.AbsolutePath)
		cmd.WaitDelay = 2 * time.Second
		payload, err := json.Marshal(source)
		if err != nil {
			return nil, err
		}
		cmd.Stdin = bytes.NewReader(payload)
		var out, stderr notebookOutput
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err = runNotebookProcess(cmd)
		if errors.Is(runCtx.Err(), context.Canceled) {
			return nil, runCtx.Err()
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return &c.NotebookRunResult{Stdout: out.String(), Stderr: stderr.String(), ExitCode: -1, TimedOut: true}, nil
		}
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return nil, err
		}
		return &c.NotebookRunResult{Stdout: out.String(), Stderr: stderr.String(), ExitCode: cmd.ProcessState.ExitCode()}, nil
	}
	return nil, errors.New("Python was not found")
}
