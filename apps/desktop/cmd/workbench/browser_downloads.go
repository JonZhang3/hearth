package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

// browserDownload ties a row in the downloads list to the page that started
// it. Browser pages save into the user's Downloads folder, as a desktop
// browser does, and the files stay there for the user to manage.
type browserDownload struct {
	key browserDownloadKey
	// lease is the Agent that asked for this download, if any. It learns the
	// saved path when the download completes.
	lease *browserAgentLease
	// started is set once the page was given a destination. Before then the
	// page waits, and stopping the download has to give it one.
	started bool
}

// browserDownloadRepeat is how soon after one download another from the same
// page counts as the page downloading several files, which the user allows
// for each site, as Chrome asks.
const browserDownloadRepeat = 5 * time.Second

// browserDownloadSites holds a page's downloads awaiting the user's answer
// and the answers given for each site.
type browserDownloadSites struct {
	last    time.Time
	allowed map[string]bool
	waiting map[string][]*downloadTask
}

// Download IDs are unique per guest, so the guest's generation is part of
// the key.
type browserDownloadKey struct {
	page       *browserPage
	generation uint64
	id         int
}

type browserDownloadEvent struct {
	Method string `json:"method"`
	Params struct {
		Download int    `json:"download"`
		Name     string `json:"name"`
		URL      string `json:"url"`
		State    string `json:"state"`
		Path     string `json:"path"`
		Received int64  `json:"received,string"`
		Total    int64  `json:"total,string"`
	} `json:"params"`
}

const browserDownloadEventPrefix = `{"method":"Hearth.download`

func (d *desktop) receiveBrowserDownload(tab browserKey, page *browserPage, raw string) {
	var event browserDownloadEvent
	if json.Unmarshal([]byte(raw), &event) != nil {
		return
	}
	key := browserDownloadKey{page, page.generation, event.Params.Download}
	switch event.Method {
	case "Hearth.downloadBlocked":
		d.toasts.Show(u.ToastWarning, d.tr.DownloadsRemotePage(), u.ToastOptions{})
	case "Hearth.downloadRequest":
		d.startBrowserDownload(tab, key, event)
	case "Hearth.downloadUpdate":
		if task := d.browser.downloads[key]; task != nil {
			d.updateBrowserDownload(task, event)
		}
	}
}

func (d *desktop) startBrowserDownload(tab browserKey, key browserDownloadKey, event browserDownloadEvent) {
	if key.page.remoteGuest {
		// The browser refuses these itself. Stop one that got here anyway.
		d.controlBrowserDownload(key, map[string]any{"action": "cancel"})
		d.controlBrowserDownload(key, map[string]any{"action": "continue", "path": browserDownloadDiscardPath()})
		d.toasts.Show(u.ToastWarning, d.tr.DownloadsRemotePage(), u.ToastOptions{})
		return
	}
	name := browserDownloadName(event.Params.Name)
	task := &downloadTask{
		id: uuid.NewString(), worktree: tab.worktree, source: browserDownloadSource(event.Params.URL), relativePath: name,
		progress: downloadProgress{phase: downloadConnecting, total: max(event.Params.Total, 0)},
		browser:  &browserDownload{key: key},
	}
	if lease := key.page.agentDownload; lease != nil && d.browser.agents[lease.id] == lease {
		key.page.agentDownload = nil
		task.browser.lease = lease
		lease.events.downloadTask = task
	}
	task.cancel = func() { d.cancelBrowserDownload(task) }
	if d.browser.downloads == nil {
		d.browser.downloads = make(map[browserDownloadKey]*downloadTask)
	}
	d.browser.downloads[key] = task
	d.downloads.tasks = slices.Insert(d.downloads.tasks, 0, task)
	d.downloadsChanged()
	if task.browser.lease == nil && !d.allowBrowserDownload(key.page, task) {
		return
	}
	d.chooseBrowserDownloadPath(task, name)
}

// allowBrowserDownload reports whether a page's download may start now. A
// page that starts another download right after one waits for the user to
// allow the site, so a page cannot fill the Downloads folder on its own. An
// Agent's requested download is the Agent's choice and is not held.
func (d *desktop) allowBrowserDownload(page *browserPage, task *downloadTask) bool {
	sites := &page.downloadSites
	site := browserDownloadSource(page.address)
	now := time.Now()
	recent := !sites.last.IsZero() && now.Sub(sites.last) < browserDownloadRepeat
	sites.last = now
	if allowed, answered := sites.allowed[site]; answered {
		if !allowed {
			d.refuseBrowserDownload(task)
		}
		return allowed
	}
	if !recent {
		return true
	}
	if sites.waiting == nil {
		sites.waiting = make(map[string][]*downloadTask)
	}
	sites.waiting[site] = append(sites.waiting[site], task)
	if len(sites.waiting[site]) > 1 {
		return false
	}
	label := site
	if label == "" {
		label = page.address
	}
	options := mygo.MessageOptions{
		Parent: d.window, Type: mygo.MessageWarning, Title: d.tr.DownloadsTitle(), Message: d.tr.DownloadsMultiple(label),
		Buttons: []string{d.tr.DownloadsAllow(), d.tr.DownloadsBlock()}, CancelButton: 1, DefaultButton: 1,
	}
	d.runCloseWork(func() {
		result, err := mygo.Dialog.Message(options)
		allowed := err == nil && result.Button == 0
		mygo.RunOnMain(func() {
			if sites.allowed == nil {
				sites.allowed = make(map[string]bool)
			}
			sites.allowed[site] = allowed
			held := sites.waiting[site]
			delete(sites.waiting, site)
			for _, task := range held {
				// A held download the user removed, or whose tab closed, is
				// already settled.
				if d.browser.downloads[task.browser.key] != task {
					continue
				}
				if allowed {
					d.chooseBrowserDownloadPath(task, task.relativePath)
				} else {
					d.refuseBrowserDownload(task)
				}
			}
		})
	})
	return false
}

// refuseBrowserDownload stops a download that has no destination yet and
// takes it off the list.
func (d *desktop) refuseBrowserDownload(task *downloadTask) {
	d.stopUnstartedBrowserDownload(task)
	d.finishBrowserDownload(task, nil, true)
}

// stopUnstartedBrowserDownload ends a download the page still holds for a
// destination: the page drops it on its first update after the cancel.
func (d *desktop) stopUnstartedBrowserDownload(task *downloadTask) {
	task.browser.started = true
	d.controlBrowserDownload(task.browser.key, map[string]any{"action": "cancel"})
	d.controlBrowserDownload(task.browser.key, map[string]any{"action": "continue", "path": browserDownloadDiscardPath()})
}

func browserDownloadDiscardPath() string {
	return filepath.Join(os.TempDir(), "hearth-download-"+uuid.NewString())
}

// chooseBrowserDownloadPath picks a file name that neither an existing file
// nor another active download uses, then lets the page start writing it.
func (d *desktop) chooseBrowserDownloadPath(task *downloadTask, name string) {
	directory := d.browser.downloadsDirectory
	taken := make(map[string]bool)
	for _, other := range d.downloads.tasks {
		if other.cancel != nil && other.target.path != "" {
			taken[strings.ToLower(other.target.path)] = true
		}
	}
	go func() {
		if directory == "" {
			directory = userDownloadsDirectory()
		}
		path, err := uniqueBrowserDownloadPath(directory, name, taken)
		mygo.RunOnMain(func() {
			key := task.browser.key
			if d.browser.downloads[key] != task {
				// Stopped while its name was chosen; stopping gave the page
				// its destination.
				return
			}
			if err == nil && slices.ContainsFunc(d.downloads.tasks, func(other *downloadTask) bool {
				return other != task && other.cancel != nil && strings.EqualFold(other.target.path, path)
			}) {
				// Another download took the name meanwhile.
				d.chooseBrowserDownloadPath(task, name)
				return
			}
			if err != nil {
				// The page still waits for a destination. Give it one in the
				// temporary folder and stop it there.
				d.stopUnstartedBrowserDownload(task)
				d.finishBrowserDownload(task, err, false)
				return
			}
			task.browser.started = true
			d.controlBrowserDownload(key, map[string]any{"action": "continue", "path": path})
			task.target = downloadDestination{path: path, name: filepath.Base(path)}
			task.relativePath = filepath.Base(path)
			d.downloadsChanged()
		})
	}()
}

func (d *desktop) controlBrowserDownload(key browserDownloadKey, params map[string]any) {
	page := key.page
	if page.generation != key.generation || page.page == nil {
		return
	}
	params["download"] = key.id
	d.browser.agentCall++
	msg, err := json.Marshal(map[string]any{"id": d.browser.agentCall, "method": "Hearth.download", "params": params})
	if err == nil {
		page.page.Send(b.AutomationCommand, string(msg), 0)
	}
}

func (d *desktop) updateBrowserDownload(task *downloadTask, event browserDownloadEvent) {
	p := event.Params
	switch p.State {
	case "progress":
		before := d.downloads.meter(true)
		task.progress = downloadProgress{phase: downloadTransferring, written: p.Received, total: max(p.Total, 0)}
		if d.downloads.browser.open || before != d.downloads.meter(true) {
			d.window.Invalidate()
		}
	case "complete":
		if p.Path != "" {
			task.target = downloadDestination{path: p.Path, name: filepath.Base(p.Path)}
			task.relativePath = filepath.Base(p.Path)
		}
		task.progress.written, task.progress.total = p.Received, p.Received
		d.finishBrowserDownload(task, nil, false)
	default:
		d.finishBrowserDownload(task, errors.New(d.tr.DownloadsInterrupted()), task.stopping)
	}
}

// cancelBrowserDownload stops a download from the downloads list. The page
// may never report the cancellation, for example while it closes, so the row
// settles now.
func (d *desktop) cancelBrowserDownload(task *downloadTask) {
	if task.browser.started {
		d.controlBrowserDownload(task.browser.key, map[string]any{"action": "cancel"})
	} else {
		d.stopUnstartedBrowserDownload(task)
	}
	mygo.RunOnMain(func() {
		if d.browser.downloads[task.browser.key] == task {
			d.finishBrowserDownload(task, nil, true)
		}
	})
}

func (d *desktop) finishBrowserDownload(task *downloadTask, err error, canceled bool) {
	delete(d.browser.downloads, task.browser.key)
	if lease := task.browser.lease; lease != nil && lease.events.downloadTask == task {
		lease.events.download = &browserAgentDownload{
			Complete: err == nil && !canceled, Path: task.target.path, Bytes: task.progress.written,
		}
	}
	d.finishDownload(task, err, canceled)
}

// endBrowserPageDownloads settles the downloads of a page whose guest closes.
// Closing the guest cancels them.
func (d *desktop) endBrowserPageDownloads(page *browserPage) {
	for key, task := range d.browser.downloads {
		if key.page == page {
			d.finishBrowserDownload(task, errors.New(d.tr.DownloadsTabClosed()), false)
		}
	}
}

func browserDownloadSource(address string) string {
	if parsed, err := url.Parse(address); err == nil && parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	return ""
}

var windowsDeviceNames = []string{"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9"}

// browserDownloadName makes a page-suggested name safe on every platform. A
// page chooses it, so it must not name a folder, a hidden file or a device.
func browserDownloadName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" {
		return "download"
	}
	// Windows reserves a device name with any extensions, as CON.tar.gz.
	if device, _, _ := strings.Cut(name, "."); slices.Contains(windowsDeviceNames, strings.ToUpper(strings.TrimRight(device, " "))) {
		name = "_" + name
	}
	ext := filepath.Ext(name)
	// Leave room for a " (n)" suffix within common file name limits.
	for len(name) > 200 {
		stem := strings.TrimSuffix(name, ext)
		if stem == "" || len(ext) >= 200 {
			stem, ext = name, ""
		}
		_, size := utf8.DecodeLastRuneInString(stem)
		name = stem[:len(stem)-size] + ext
	}
	return name
}

func uniqueBrowserDownloadPath(directory, name string, taken map[string]bool) (string, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := range 10000 {
		candidate := name
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		path := filepath.Join(directory, candidate)
		if taken[strings.ToLower(path)] {
			continue
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return path, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("No unused download file name")
}

// userDownloadsDirectory returns the folder desktop browsers save into.
func userDownloadsDirectory() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	if runtime.GOOS == "linux" {
		if dir := xdgDownloadsDirectory(home); dir != "" {
			return dir
		}
	}
	return filepath.Join(home, "Downloads")
}

// xdgDownloadsDirectory reads XDG_DOWNLOAD_DIR from user-dirs.dirs.
func xdgDownloadsDirectory(home string) string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	file, err := os.Open(filepath.Join(config, "user-dirs.dirs"))
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		value, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), "XDG_DOWNLOAD_DIR=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"`)
		value = strings.Replace(value, "$HOME", home, 1)
		if filepath.IsAbs(value) && filepath.Clean(value) != filepath.Clean(home) {
			return value
		}
	}
	return ""
}
