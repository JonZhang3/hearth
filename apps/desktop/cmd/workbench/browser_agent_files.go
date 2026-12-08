package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

func (d *desktop) browserAgentFiles(ctx context.Context, lease *browserAgentLease, epoch int, args browserAgentArguments) (c.BrowserAgentResult, error) {
	if args.Action == "download" {
		return d.browserAgentDownload(ctx, lease, epoch, args.Ref)
	}
	if args.Action != "upload" {
		return c.BrowserAgentResult{}, errors.New("Unknown browser file action")
	}
	return d.browserAgentUpload(ctx, lease, epoch, args.Ref, d.chooseBrowserAgentUploadFile)
}

type browserAgentUploadTarget struct {
	PageURL  string `json:"pageURL"`
	FrameURL string `json:"frameURL"`
	Document int    `json:"document"`
}

func (d *desktop) browserAgentUpload(ctx context.Context, lease *browserAgentLease, epoch int, label string,
	choose func(context.Context, *browserAgentLease, string) (string, error),
) (c.BrowserAgentResult, error) {
	ref, err := d.browserAgentRef(ctx, lease, label)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	world, err := d.browserAgentWorld(ctx, lease)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	// Recheck the ref after reconciling the current document.
	if _, err := d.browserAgentRef(ctx, lease, label); err != nil {
		return c.BrowserAgentResult{}, err
	}
	var target browserAgentUploadTarget
	if err := d.browserEvaluate(ctx, lease, world, epoch, "fileInputTarget", ref, &target); err != nil {
		return c.BrowserAgentResult{}, err
	}
	destination, err := browserAgentUploadDestination(target)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	path, err := choose(ctx, lease, destination)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return c.BrowserAgentResult{}, err
	}
	if !filepath.IsAbs(path) {
		return c.BrowserAgentResult{}, errors.New("No local file was selected")
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return c.BrowserAgentResult{}, errors.New("The selected local file is unavailable")
	}
	currentWorld, err := d.browserAgentWorld(ctx, lease)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	if currentWorld != world {
		return c.BrowserAgentResult{}, errors.New("The upload page changed while choosing the file")
	}
	encoded, err := json.Marshal(target)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	var node struct {
		Result struct{ ObjectID string }
	}
	if err := d.browserCDP(ctx, lease, epoch, "Runtime.evaluate", map[string]any{
		"expression": "globalThis.hearthBrowser.fileInput(" + strconv.Itoa(ref) + "," + string(encoded) + ")", "contextId": world, "objectGroup": "Hearth browser upload",
	}, &node); err != nil {
		return c.BrowserAgentResult{}, err
	}
	if node.Result.ObjectID == "" {
		return c.BrowserAgentResult{}, errors.New("The upload destination changed while choosing the file")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = d.browserCDP(cleanup, lease, 0, "Runtime.releaseObject", map[string]any{"objectId": node.Result.ObjectID}, nil)
	}()
	if err := d.browserCDP(ctx, lease, epoch, "DOM.setFileInputFiles", map[string]any{
		"objectId": node.Result.ObjectID, "files": []string{path},
	}, nil); err != nil {
		return c.BrowserAgentResult{}, err
	}
	return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "file": filepath.Base(path)}), nil
}

// Show the destination origin in the native chooser. Only the user's selection
// is sent to the file input and never a pathname supplied by the Agent.
func (d *desktop) chooseBrowserAgentUploadFile(ctx context.Context, lease *browserAgentLease, destination string) (string, error) {
	options, err := browserOnMain(ctx, func() (mygo.OpenDialogOptions, error) {
		if d.browser.agents[lease.id] != lease || d.quitRequest != nil {
			return mygo.OpenDialogOptions{}, errors.New("Browser tab is unavailable")
		}
		if d.browser.uploadPickerOpen {
			return mygo.OpenDialogOptions{}, errors.New("A browser file picker is already open")
		}
		d.browser.uploadPickerOpen = true
		prompt := d.tr.BrowserUploadFileTo(destination)
		return mygo.OpenDialogOptions{Parent: d.window, Title: prompt, Message: prompt}, nil
	})
	if err != nil {
		return "", err
	}
	type selection struct {
		path string
		err  error
	}
	selected := make(chan selection, 1)
	go func() {
		defer mygo.RunOnMain(func() { d.browser.uploadPickerOpen = false })
		if err := ctx.Err(); err != nil {
			selected <- selection{err: err}
			return
		}
		paths, err := mygo.Dialog.Open(options)
		if err == nil && len(paths) != 1 {
			err = errors.New("The user did not select a file")
		}
		result := selection{err: err}
		if err == nil {
			result.path = paths[0]
		}
		selected <- result
	}()
	select {
	case result := <-selected:
		return result.path, result.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func browserAgentUploadDestination(target browserAgentUploadTarget) (string, error) {
	if target.Document == 0 {
		return "", errors.New("The reference is not an available file input")
	}
	origin := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || !validBrowserURL(raw) || raw == blankBrowserPage || u.User != nil {
			return ""
		}
		return u.Scheme + "://" + u.Host
	}
	page, frame := origin(target.PageURL), origin(target.FrameURL)
	if frame == "" && (target.FrameURL == "about:srcdoc" || target.FrameURL == "about:blank") {
		// fileInputTarget only returns targets accessible from the top document.
		frame = page
	}
	if page == "" || frame == "" {
		return "", errors.New("The file input has no identifiable web destination")
	}
	if page != frame {
		return frame + " · " + page, nil
	}
	return frame, nil
}

func (d *desktop) browserAgentDownload(ctx context.Context, lease *browserAgentLease, epoch int, label string) (c.BrowserAgentResult, error) {
	var world, ref int
	if label != "" {
		var err error
		world, err = d.browserAgentWorld(ctx, lease)
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
		ref, err = d.browserAgentRef(ctx, lease, label)
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
	}
	if !filepath.IsAbs(d.browser.root) {
		return c.BrowserAgentResult{}, errors.New("Browser downloads directory is unavailable")
	}
	downloads := filepath.Join(filepath.Dir(d.browser.root), "downloads")
	if err := os.MkdirAll(downloads, 0700); err != nil {
		return c.BrowserAgentResult{}, err
	}
	directory, err := os.MkdirTemp(downloads, "Hearth-")
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	defer func() { _ = os.Remove(directory) }()
	_, err = browserOnMain(ctx, func() (bool, error) {
		lease.events.download = nil
		return true, nil
	})
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = d.browserCDP(cleanup, lease, 0, "Hearth.disarmDownload", nil, nil)
	}()
	if err := d.browserCDP(ctx, lease, epoch, "Hearth.armDownload", map[string]any{"directory": directory}, nil); err != nil {
		return c.BrowserAgentResult{}, err
	}
	if ref != 0 {
		if _, err := d.browserAgentClickRef(ctx, lease, world, epoch, ref, nil); err != nil {
			return c.BrowserAgentResult{}, err
		}
	}
	var transfer *browserAgentDownload
	if err := browserPoll(ctx, func() bool {
		transfer, _ = browserOnMain(ctx, func() (*browserAgentDownload, error) { return lease.events.download, nil })
		return transfer != nil
	}); err != nil {
		return c.BrowserAgentResult{}, errors.New("Download did not complete before the browser tool timed out")
	}
	if !transfer.Complete || filepath.Dir(filepath.Clean(transfer.Path)) != directory {
		return c.BrowserAgentResult{}, errors.New("Browser download failed")
	}
	return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "path": transfer.Path, "bytes": transfer.Bytes}), nil
}
