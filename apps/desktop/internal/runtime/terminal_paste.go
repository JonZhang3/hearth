package runtime

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"slices"
	"strings"
	"unicode"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	terminalPasteLimit = 12 << 20
	// terminalPasteStorage bounds the images kept for one pane.
	terminalPasteStorage = 32 << 20
)

var errTerminalPasteStorage = errors.New("terminal image storage limit reached")

type terminalPastedImage struct {
	path string
	size int
}

// terminalAnnotationLimit leaves room for the bracketed paste markers.
const terminalAnnotationLimit = 64<<10 - len("\x1b[200~\x1b[201~")

// stagePasteImage saves a PNG or JPEG the pane's program can read by path.
// It is removed with the pane, or once newer images need its room. The
// newest keep images belong to the same paste and stay.
func (p *terminalPane) stagePasteImage(data []byte, keep int) (string, error) {
	select {
	case <-p.term.Done():
		return "", errors.New("terminal process has exited")
	default:
	}
	if len(data) > terminalPasteLimit {
		return "", errTerminalPasteStorage
	}
	info, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || info.Width <= 0 || info.Height <= 0 || int64(info.Width)*int64(info.Height) > 16_000_000 {
		return "", errors.New("invalid terminal image")
	}
	extension := map[string]string{"png": ".png", "jpeg": ".jpg"}[format]
	if extension == "" {
		return "", errors.New("invalid terminal image")
	}
	for p.pasteBytes+len(data) > terminalPasteStorage {
		if len(p.pasted) <= keep {
			return "", errTerminalPasteStorage
		}
		p.dropPasted(0)
	}
	if p.pasteDirectory == "" {
		p.pasteDirectory, err = os.MkdirTemp("", "hearth-terminal-paste-")
		if err != nil {
			return "", err
		}
	}
	file, err := os.CreateTemp(p.pasteDirectory, "image-*"+extension)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	p.pasteBytes += len(data)
	p.pasted = append(p.pasted, terminalPastedImage{file.Name(), len(data)})
	return file.Name(), nil
}

func (p *terminalPane) dropPasted(i int) {
	_ = os.Remove(p.pasted[i].path)
	p.pasteBytes -= p.pasted[i].size
	p.pasted = slices.Delete(p.pasted, i, i+1)
}

// stageAnnotation pastes Browser feedback into the pane's agent without
// submitting it. Nothing reaches the PTY unless the agent awaits a prompt.
func (p *terminalPane) stageAnnotation(ctx context.Context, input *c.TerminalAnnotation) (accepted bool, err error) {
	unavailable := sshPromptError("TERMINAL_AGENT_NOT_READY", "The terminal agent is not ready for Browser feedback.")
	if p.hooks != nil && (!p.hooks.active() || p.statusOff) {
		return false, sshPromptError("TERMINAL_AGENT_HOOKS_DISABLED", "Agent status hooks are turned off.")
	}
	if p.hooks == nil || p.provider == "" {
		return false, unavailable
	}
	kind, activity := p.hooks.annotationAgent(p.activityHookToken())
	if kind == "" {
		return false, unavailable
	}
	if input == nil || len(input.Contexts) == 0 || len(input.Contexts) > 100 || len(input.Images) > c.ChatDraftImageLimit {
		return false, errors.New("invalid terminal annotation")
	}
	images := make(map[string][]byte, len(input.Images))
	for _, image := range input.Images {
		if image.ID == "" || images[image.ID] != nil || len(image.Data) == 0 {
			return false, errors.New("invalid terminal annotation image")
		}
		images[image.ID] = image.Data
	}
	for _, ref := range input.Contexts {
		if err := validateBrowserAnnotation(ref); err != nil {
			return false, err
		}
		if id := ref.BrowserAnnotation.ImageID; id != "" && images[id] == nil {
			return false, errors.New("terminal annotation image is missing")
		}
	}
	paths := make(map[string]string, len(images))
	defer func() {
		if !accepted {
			for range paths {
				p.dropPasted(len(p.pasted) - 1)
			}
		}
	}()
	for id, data := range images {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		path, err := p.stagePasteImage(data, len(paths))
		if errors.Is(err, errTerminalPasteStorage) {
			return false, sshPromptError("TERMINAL_ANNOTATION_TOO_LARGE", "The Browser feedback images are too large for one paste.")
		}
		if err != nil {
			return false, err
		}
		paths[id] = path
	}
	prompt, err := renderBrowserFeedback(input.Contexts, func(ref c.ChatFileContext) string {
		return paths[ref.BrowserAnnotation.ImageID]
	}, terminalAnnotationLimit)
	if err != nil {
		return false, err
	}
	currentKind, currentActivity := p.hooks.annotationAgent(p.activityHookToken())
	if kind != currentKind || activity != currentActivity || ctx.Err() != nil {
		return false, unavailable
	}
	select {
	case <-p.term.Done():
		return false, unavailable
	default:
	}
	prompt = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, prompt)
	if len(prompt) > terminalAnnotationLimit {
		return false, sshPromptError("TERMINAL_ANNOTATION_TOO_LARGE", "The Browser feedback is too large for one paste.")
	}
	if !p.term.PasteBracketed(prompt) {
		return false, unavailable
	}
	return true, nil
}
