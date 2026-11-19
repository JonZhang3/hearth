package platform

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CopyNativeFile publishes the standard desktop file-paste representations.
func CopyNativeFile(path string) error {
	fileURL := (&url.URL{Scheme: "file", Path: path}).String()
	format, payload := "text/uri-list", fileURL+"\r\n"
	if strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "gnome") {
		format, payload = "x-special/gnome-copied-files", "copy\n"+fileURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var command *exec.Cmd
	if _, err := exec.LookPath("wl-copy"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		command = exec.CommandContext(ctx, "wl-copy", "--type", format)
	} else {
		command = exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-t", format, "-i")
	}
	command.Stdin = strings.NewReader(payload)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("file clipboard: %w: %s", err, output)
	}
	return nil
}
