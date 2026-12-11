package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	if errors.Is(err, errBrowserUploadPending) {
		return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "status": "waiting_for_user",
			"next": "The file picker is still open. Call browser_files upload again with the same ref after the user chooses a file."}), nil
	}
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

// errBrowserUploadPending reports that the user is still choosing a file. The
// native chooser cannot be dismissed programmatically, so it outlives the tool
// call and a later call with the same destination collects the selection.
var errBrowserUploadPending = errors.New("upload pending")

type browserUploadPicker struct {
	lease       *browserAgentLease
	destination string
	done        chan struct{}
	path        string
	err         error
}

// Show the destination origin in the native chooser. Only the user's selection
// is sent to the file input and never a pathname supplied by the Agent.
func (d *desktop) chooseBrowserAgentUploadFile(ctx context.Context, lease *browserAgentLease, destination string) (string, error) {
	picker, err := browserOnMain(ctx, func() (*browserUploadPicker, error) {
		if d.browser.agents[lease.id] != lease || d.quitRequest != nil {
			return nil, errors.New("Browser tab is unavailable")
		}
		if picker := d.browser.uploadPicker; picker != nil &&
			(d.browser.agents[picker.lease.id] != picker.lease || picker.lease != lease || picker.destination != destination) {
			select {
			case <-picker.done:
				// Another request replaces a selection the chooser already returned.
				d.browser.uploadPicker = nil
			default:
			}
		}
		if picker := d.browser.uploadPicker; picker != nil {
			if picker.lease != lease || picker.destination != destination {
				return nil, errors.New("A browser file picker is already open")
			}
			return picker, nil
		}
		picker := &browserUploadPicker{lease: lease, destination: destination, done: make(chan struct{})}
		d.browser.uploadPicker = picker
		prompt := d.tr.BrowserUploadFileTo(destination)
		options := mygo.OpenDialogOptions{Parent: d.window, Title: prompt, Message: prompt}
		// The user, not the Agent, must act next; say so on the page.
		endStatus := d.beginBrowserAgentStatus(lease, "choose_file")
		go func() {
			defer endStatus()
			paths, err := mygo.Dialog.Open(options)
			if err == nil && len(paths) != 1 {
				err = errors.New("The user did not select a file")
			}
			mygo.RunOnMain(func() {
				// Keep the selection for the Agent's next call. A selection whose
				// lease ended is dropped by the next chooser.
				picker.err = err
				if err == nil {
					picker.path = paths[0]
				}
				close(picker.done)
			})
		}()
		return picker, nil
	})
	if err != nil {
		return "", err
	}
	// Leave time to apply the selection before the tool call deadline.
	wait := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		wait, cancel = context.WithDeadline(ctx, deadline.Add(-3*time.Second))
		defer cancel()
	}
	select {
	case <-picker.done:
	case <-wait.Done():
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errBrowserUploadPending
	}
	_, err = browserOnMain(ctx, func() (bool, error) {
		if d.browser.uploadPicker == picker {
			d.browser.uploadPicker = nil
		}
		return true, nil
	})
	if err != nil {
		return "", err
	}
	return picker.path, picker.err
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
	// The page's next download belongs to this call. It saves into the
	// user's Downloads folder and appears in the downloads list like any
	// other, so the file stays when the call ends.
	_, err := browserOnMain(ctx, func() (bool, error) {
		page := d.browser.pages[lease.key]
		if page == nil || page.agentOwner != lease.id {
			return false, errBrowserPageUnavailable
		}
		page.agentDownload = lease
		lease.events.download, lease.events.downloadTask = nil, nil
		return true, nil
	})
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	defer mygo.RunOnMain(func() {
		if page := d.browser.pages[lease.key]; page != nil && page.agentDownload == lease {
			page.agentDownload = nil
		}
		lease.events.downloadTask = nil
	})
	if ref != 0 {
		if _, err := d.browserAgentClickRef(ctx, lease, world, epoch, ref, nil); err != nil {
			return c.BrowserAgentResult{}, err
		}
	}
	var transfer *browserAgentDownload
	var saving string
	if err := browserPoll(ctx, func() bool {
		transfer, _ = browserOnMain(ctx, func() (*browserAgentDownload, error) {
			if task := lease.events.downloadTask; task != nil {
				saving = task.target.path
			}
			return lease.events.download, nil
		})
		return transfer != nil
	}); err != nil {
		if saving != "" {
			return c.BrowserAgentResult{}, fmt.Errorf("The download is still in progress and will be saved to %s", saving)
		}
		return c.BrowserAgentResult{}, errors.New("No download started before the browser tool timed out")
	}
	if !transfer.Complete {
		return c.BrowserAgentResult{}, errors.New("Browser download failed")
	}
	return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "path": transfer.Path, "bytes": transfer.Bytes}), nil
}
