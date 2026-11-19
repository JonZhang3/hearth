package runtime

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const nativeTerminalPasteLimit = 12 << 20

func (p *nativeTerminalPane) stagePasteImage(data []byte) (string, error) {
	select {
	case <-p.term.Done():
		return "", errors.New("terminal process has exited")
	default:
	}
	if len(data) > nativeTerminalPasteLimit || p.pasteBytes+len(data) > 32<<20 {
		return "", errors.New("terminal image storage limit reached")
	}
	info, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || info.Width <= 0 || info.Height <= 0 || int64(info.Width)*int64(info.Height) > 16_000_000 {
		return "", errors.New("invalid terminal clipboard image")
	}
	if p.pasteDirectory == "" {
		p.pasteDirectory, err = os.MkdirTemp("", "hearth-terminal-paste-")
		if err != nil {
			return "", err
		}
	}
	file, err := os.CreateTemp(p.pasteDirectory, "image-*.png")
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	p.pasteBytes += len(data)
	return file.Name(), nil
}

var terminalScreenshotToken = regexp.MustCompile(`\[\[SCREENSHOT_([0-9]+)\]\]`)

func (p *nativeTerminalPane) stageAnnotation(ctx context.Context, input *c.NativeTerminalAnnotation) (accepted bool, err error) {
	unavailable := errors.New("The active terminal agent is not ready for Browser feedback")
	if p.hooks == nil || p.provider == "" {
		return false, unavailable
	}
	kind, activity, _ := p.hooks.status(p.activityHookToken())
	if kind == "" || activity != "idle" && activity != "done" {
		return false, unavailable
	}
	if input == nil || len(input.Prompt) == 0 || len(input.Prompt) > 60_000 ||
		len(input.Screenshots) == 0 || len(input.Screenshots) > 20 {
		return false, errors.New("invalid terminal annotation")
	}
	matches := terminalScreenshotToken.FindAllStringSubmatch(input.Prompt, -1)
	if len(matches) != len(input.Screenshots) {
		return false, errors.New("invalid terminal annotation screenshot references")
	}
	for i, match := range matches {
		if match[1] != strconv.Itoa(i+1) {
			return false, errors.New("invalid terminal annotation screenshot order")
		}
	}
	paths := make([]string, 0, len(matches))
	before := p.pasteBytes
	defer func() {
		if !accepted {
			for _, path := range paths {
				_ = os.Remove(path)
			}
			p.pasteBytes = before
		}
	}()
	prompt := input.Prompt
	for i, image := range input.Screenshots {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		path, err := p.stagePasteImage(image)
		if err != nil {
			return false, err
		}
		paths = append(paths, path)
		prompt = strings.Replace(prompt, matches[i][0], path, 1)
	}
	currentKind, currentActivity, _ := p.hooks.status(p.activityHookToken())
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
	if len(prompt)+len("\x1b[200~\x1b[201~") > 64<<10 {
		return false, errors.New("terminal annotation input is too large")
	}
	if !p.term.PasteBracketed(prompt) {
		return false, unavailable
	}
	return true, nil
}
