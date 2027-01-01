package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"iter"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// claudeAgentTranscriptPoll is how often a running fork's transcript is read.
const claudeAgentTranscriptPoll = 250 * time.Millisecond

// claudeAgentTranscriptLookups bounds how long a fork waits for its session's
// transcript to appear before it is followed no more.
const claudeAgentTranscriptLookups = 40

// claudeAgentTranscripts follows the transcripts of the sub-agents a turn's
// forked commands run. Their rows reach the turn as the stream events Claude
// replays once the fork ends, keyed alike, so the replay changes nothing.
type claudeAgentTranscripts struct {
	ctx      context.Context
	cancel   context.CancelFunc
	config   string
	rows     chan map[string]any
	finished map[string]chan struct{}
	stops    map[string]chan struct{}
}

func newClaudeAgentTranscripts(ctx context.Context, config string) *claudeAgentTranscripts {
	ctx, cancel := context.WithCancel(ctx)
	return &claudeAgentTranscripts{ctx: ctx, cancel: cancel, config: config, rows: make(chan map[string]any, 64), finished: map[string]chan struct{}{}, stops: map[string]chan struct{}{}}
}

func (t *claudeAgentTranscripts) stop() { t.cancel() }

// follow reads task's transcript in session until finish or the turn ends.
func (t *claudeAgentTranscripts) follow(session, task string) {
	if t.config == "" || session == "" || filepath.Base(session) != session || filepath.Base(task) != task || t.stops[task] != nil {
		return
	}
	stop, finished := make(chan struct{}), make(chan struct{})
	t.stops[task], t.finished[task] = stop, finished
	go func() {
		defer close(finished)
		var path string
		var offset int64
		var pending []byte
		lookups := 0
		read := func() bool {
			if path == "" {
				// A fork's transcript sits beside its session's, found once.
				if session := newestClaudeSessionFile(t.config, session); session != "" {
					path = filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents", "agent-"+task+".jsonl")
				} else if lookups++; lookups >= claudeAgentTranscriptLookups {
					log.Printf("Claude session %s has no transcript; its forked command's steps show when it ends", session)
					return false
				} else {
					return true
				}
			}
			file, err := os.Open(path)
			if err != nil {
				return true
			}
			defer func() { _ = file.Close() }()
			if _, err = file.Seek(offset, io.SeekStart); err != nil {
				return true
			}
			data, err := io.ReadAll(file)
			if err != nil {
				return true
			}
			offset += int64(len(data))
			pending = append(pending, data...)
			for {
				end := bytes.IndexByte(pending, '\n')
				if end < 0 {
					return true
				}
				line := pending[:end]
				pending = pending[end+1:]
				var row map[string]any
				if json.Unmarshal(line, &row) != nil || row["isSidechain"] != true || row["type"] != "user" && row["type"] != "assistant" {
					continue
				}
				row["agent_id"] = task
				select {
				case t.rows <- row:
				case <-t.ctx.Done():
					return false
				}
			}
		}
		for read() {
			select {
			case <-stop:
				read()
				return
			case <-t.ctx.Done():
				return
			case <-time.After(claudeAgentTranscriptPoll):
			}
		}
	}()
}

// newestClaudeSessionFile finds session's transcript. The session can sit under
// more than one name of its folder, as /var and /private/var; Claude writes the
// newest.
func newestClaudeSessionFile(config, session string) string {
	var path string
	var newest time.Time
	matches, _ := filepath.Glob(filepath.Join(config, "projects", "*", session+".jsonl"))
	for _, match := range matches {
		if info, err := os.Stat(match); err == nil && info.ModTime().After(newest) {
			path, newest = match, info.ModTime()
		}
	}
	return path
}

// finish yields the rows task's transcript still holds once Claude reports it
// ended, and the rows other forks send meanwhile.
func (t *claudeAgentTranscripts) finish(task string) iter.Seq[map[string]any] {
	return func(yield func(map[string]any) bool) {
		stop, finished := t.stops[task], t.finished[task]
		if stop == nil {
			return
		}
		delete(t.stops, task)
		delete(t.finished, task)
		close(stop)
		for {
			select {
			case row := <-t.rows:
				if !yield(row) {
					return
				}
			case <-finished:
				for {
					select {
					case row := <-t.rows:
						if !yield(row) {
							return
						}
					default:
						return
					}
				}
			case <-t.ctx.Done():
				return
			}
		}
	}
}
