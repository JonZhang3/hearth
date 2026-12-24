package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

// downloadHistoryLimit bounds the finished downloads kept across launches.
const downloadHistoryLimit = 50

// downloadRecord is a finished download as the downloads lists show it after
// a restart.
type downloadRecord struct {
	Name         string `json:"name"`
	Source       string `json:"source,omitempty"`
	Worktree     string `json:"worktree,omitempty"`
	RelativePath string `json:"relativePath,omitempty"`
	Path         string `json:"path,omitempty"`
	Bytes        int64  `json:"bytes,omitempty"`
	Error        string `json:"error,omitempty"`
	Browser      bool   `json:"browser,omitempty"`
	Folder       bool   `json:"folder,omitempty"`
}

type downloadHistory struct {
	path  string
	saved []downloadRecord
	// loaded holds saves back until the earlier history is read, so a
	// download that finishes during startup cannot replace it.
	loaded bool
	// writes serializes saves so an older list never replaces a newer one.
	writes sync.Mutex
	latest uint64
	queued uint64
}

// mountDownloadHistory restores the finished downloads of earlier launches.
// A completed file the user has since deleted or moved is no longer listed.
func (d *desktop) mountDownloadHistory(root string) {
	d.downloadHistory = &downloadHistory{path: filepath.Join(root, "downloads.json")}
	path := d.downloadHistory.path
	go func() {
		records, err := readDownloadHistory(path)
		if err != nil {
			log.Printf("Read download history: %v", err)
		}
		records = restorableDownloads(records)
		mygo.RunOnMain(func() {
			for _, record := range records {
				d.downloads.tasks = append(d.downloads.tasks, restoredDownload(record))
			}
			d.downloadHistory.saved = records
			d.downloadHistory.loaded = true
			d.downloadsChanged()
		})
	}()
}

// restorableDownloads drops completed downloads whose file is gone.
func restorableDownloads(records []downloadRecord) []downloadRecord {
	return slices.DeleteFunc(records, func(record downloadRecord) bool {
		if record.Name == "" {
			return true
		}
		if record.Error != "" {
			return false
		}
		_, err := os.Stat(record.Path)
		return err != nil
	})
}

func readDownloadHistory(path string) ([]downloadRecord, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []downloadRecord
	return records, json.Unmarshal(raw, &records)
}

func restoredDownload(record downloadRecord) *downloadTask {
	task := &downloadTask{
		id: uuid.NewString(), worktree: record.Worktree, source: record.Source, relativePath: record.Name, folder: record.Folder,
		target:   downloadDestination{path: record.Path, name: filepath.Base(record.Path)},
		progress: downloadProgress{phase: downloadComplete, written: record.Bytes, total: record.Bytes},
	}
	if record.RelativePath != "" {
		task.relativePath = record.RelativePath
	}
	if record.Error != "" {
		task.progress.phase, task.err = downloadFailed, errors.New(record.Error)
	}
	if record.Browser {
		task.browser = &browserDownload{}
	}
	return task
}

// downloadRecords lists the finished downloads to keep, newest first.
func (d *desktop) downloadRecords() []downloadRecord {
	var records []downloadRecord
	for _, task := range d.downloads.tasks {
		// Uploads are listed for this launch only: there is nothing here to show.
		if task.cancel != nil || task.upload != nil || len(records) == downloadHistoryLimit {
			continue
		}
		record := downloadRecord{
			Name: filepath.Base(task.relativePath), Source: task.source, Worktree: task.worktree,
			Path: task.target.path, Bytes: task.progress.total, Browser: task.browser != nil, Folder: task.folder,
		}
		if task.browser == nil {
			// A failed SSH download can be retried from its Worktree file.
			record.RelativePath = task.relativePath
		}
		if task.err != nil {
			record.Error = task.err.Error()
		}
		records = append(records, record)
	}
	return records
}

// saveDownloadHistory writes the finished downloads when they changed.
func (d *desktop) saveDownloadHistory() {
	history := d.downloadHistory
	if history == nil || !history.loaded {
		return
	}
	records := d.downloadRecords()
	if slices.Equal(records, history.saved) {
		return
	}
	history.saved = records
	history.queued++
	version := history.queued
	go func() {
		history.writes.Lock()
		defer history.writes.Unlock()
		if version < history.latest {
			return
		}
		history.latest = version
		if err := writeDownloadHistory(history.path, records); err != nil {
			log.Printf("Save download history: %v", err)
		}
	}()
}

func writeDownloadHistory(path string, records []downloadRecord) error {
	if records == nil {
		records = []downloadRecord{}
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
