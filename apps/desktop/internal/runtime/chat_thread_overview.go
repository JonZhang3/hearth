package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Bounds on the overview of a Chat, in bytes where not said otherwise.
const (
	// threadOverviewTurns is how many turns one page has.
	threadOverviewTurns = 10
	// threadOverviewHeader is set aside for what is not in a turn: the header,
	// the first question and the cursor.
	threadOverviewHeader = 3_000
	// threadOverviewFloor is what every turn may take, however long the newer
	// ones are.
	threadOverviewFloor = 1_500
	// threadOverviewFiles bounds the names of changed files in a turn.
	threadOverviewFiles = 300
	// threadOverviewHint bounds the first question, in characters. It often says
	// what the Chat is about, but not reliably, so it only gets a little room.
	threadOverviewHint = 500
)

// threadReadHeader says what a Chat is and where it worked, so that relative
// paths in it can be resolved. A side Chat gets none of it.
type threadReadHeader struct {
	ThreadID  string `json:"threadId"`
	Title     string `json:"title,omitempty"`
	Status    string `json:"status,omitempty"`
	Project   string `json:"project,omitempty"`
	Directory string `json:"directory,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type threadOverview struct {
	threadReadHeader
	TurnCount int `json:"turnCount"`
	// FirstQuestion is there when the first turn is not on the first page.
	FirstQuestion string               `json:"firstQuestion,omitempty"`
	Turns         []threadOverviewTurn `json:"turns"`
	Page          struct {
		NextCursor string `json:"nextCursor,omitempty"`
	} `json:"page"`
}

// threadOverviewTurn is a turn without its details. Notes are the questions the
// agent asked, with the user's answers, and errors.
type threadOverviewTurn struct {
	Turn     int      `json:"turn"`
	AskedAt  string   `json:"askedAt,omitempty"`
	Running  bool     `json:"running,omitempty"`
	Question string   `json:"question,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	Work     string   `json:"work,omitempty"`
	Answer   string   `json:"answer,omitempty"`
}

// threadExcerpt is a text of which only the start and the end were read. The end
// is a quarter of what may be shown, as answers put their conclusions there.
type threadExcerpt struct {
	head, tail []rune
	length     int
}

// fit shortens the text in its middle until it takes at most limit bytes.
func (e threadExcerpt) fit(limit int) string {
	for show := min(e.length, threadReadMessageLimit); ; {
		text := string(e.head[:min(show, len(e.head))])
		if show < e.length {
			end := show / 4
			text = fmt.Sprintf("%s\n[%d characters omitted]\n%s", string(e.head[:show-end]), e.length-show, string(e.tail[len(e.tail)-end:]))
		}
		size := threadReadSize(text)
		if size <= limit || show <= 40 {
			return text
		}
		// The characters left out may be shorter than the others: try again.
		show = max(40, min(show-1, show*limit/size))
	}
}

// overview reads a page of turns that ends before pos, newest first. Together
// they take at most threadReadLimit bytes, and the older ones are shortened
// first, so that none is left out.
func (r threadPageReader) overview(ctx context.Context, starts []int64, pos threadReadCursor, header threadReadHeader) (threadOverview, error) {
	out := threadOverview{threadReadHeader: header, TurnCount: len(starts), Turns: []threadOverviewTurn{}}
	last := len(starts)
	for last > 0 && starts[last-1] >= pos.Before {
		last--
	}
	first := max(0, last-threadOverviewTurns)
	if last == 0 {
		return out, nil
	}
	if first > 0 {
		out.Page.NextCursor = threadReadCursor{Thread: pos.Thread, Command: pos.Command, Before: starts[first]}.encode()
	}
	if first > 0 && r.Cursor == "" {
		// The first question is the only entry read from the turns left out.
		turns, err := r.overviewTurns(ctx, starts[:1], starts[1], " AND kind='user'")
		if err != nil {
			return out, err
		}
		question := turns[0].question
		if question.length > threadOverviewHint {
			out.FirstQuestion = string(question.head[:threadOverviewHint]) + "…"
		} else {
			out.FirstQuestion = string(question.head)
		}
	}
	turns, err := r.overviewTurns(ctx, starts[first:last], pos.Before, "")
	if err != nil {
		return out, err
	}
	left := threadReadLimit - threadOverviewHeader
	for i, turn := range slices.Backward(turns) {
		// Half of what the floors leave goes to this turn, the rest to older ones.
		room := left - i*threadOverviewFloor
		if i > 0 {
			room = threadOverviewFloor + (room-threadOverviewFloor)/2
		}
		shown := turn.fit(first+i+1, header.Directory, room)
		if shown.Question == "" && shown.Work == "" && shown.Answer == "" && len(shown.Notes) == 0 {
			out.TurnCount-- // Only a Chat in which nothing was said has such a turn.
			continue
		}
		left -= threadReadSize(shown)
		out.Turns = append(out.Turns, shown)
	}
	return out, nil
}

// overviewTurn is what was read of a turn.
type overviewTurn struct {
	question, answer threadExcerpt
	notes            []threadExcerpt
	askedAt          string
	running          bool
	calls            int
	files            []string
}

// overviewTurns reads the turns with the given starts, the last of which ends at
// before.
func (r threadPageReader) overviewTurns(ctx context.Context, starts []int64, before int64, condition string) ([]overviewTurn, error) {
	turns := make([]overviewTurn, len(starts))
	rows, err := r.conn.QueryContext(ctx, r.prefix+`SELECT ordinal,kind,status IN ('pending','streaming','running'),coalesce(created,''),
		CASE kind WHEN 'tool' THEN '' ELSE substr(body,1,?) END,CASE kind WHEN 'tool' THEN '' ELSE substr(body,-?) END,
		CASE kind WHEN 'tool' THEN 0 ELSE length(body) END,coalesce(files,'[]')
		FROM entries WHERE ordinal>=? AND ordinal<?`+condition+` ORDER BY ordinal,id`,
		append(slices.Clone(r.args), threadReadMessageLimit, threadReadMessageLimit/4, starts[0], before)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	index := 0
	for rows.Next() {
		var ordinal int64
		var kind, created, head, tail, files string
		var running bool
		var text threadExcerpt
		if err := rows.Scan(&ordinal, &kind, &running, &created, &head, &tail, &text.length, &files); err != nil {
			return nil, err
		}
		text.head, text.tail = []rune(head), []rune(tail)
		for index+1 < len(starts) && ordinal >= starts[index+1] {
			index++
		}
		turn := &turns[index]
		turn.running = turn.running || running
		switch kind {
		case "user":
			turn.question, turn.askedAt = text, created
		case "assistant":
			// The last message of a turn is its answer. Those before it tell what
			// the agent was about to do.
			if text.length > 0 {
				turn.answer = text
			}
		case "user-input", "error":
			turn.notes = append(turn.notes, text)
		case "tool":
			turn.calls++
			var paths []string
			if err := json.Unmarshal([]byte(files), &paths); err != nil {
				return nil, err
			}
			for _, path := range paths {
				if !slices.Contains(turn.files, path) {
					turn.files = append(turn.files, path)
				}
			}
		}
	}
	return turns, rows.Err()
}

// fit shortens a turn to about room bytes: the notes take at most half of it,
// and question and answer share what is left.
func (t overviewTurn) fit(number int, directory string, room int) threadOverviewTurn {
	shown := threadOverviewTurn{Turn: number, AskedAt: t.askedAt, Running: t.running, Work: t.work(directory)}
	room -= threadReadSize(shown) + len(`"question":,"answer":,"notes":[],`)
	const notes = 4
	for _, note := range t.notes[max(0, len(t.notes)-notes):] {
		shown.Notes = append(shown.Notes, note.fit(room/(2*notes)))
	}
	room -= threadReadSize(shown.Notes)
	shown.Question = t.question.fit(max(room/2, room-threadReadSize(t.answer.fit(room))))
	shown.Answer = t.answer.fit(room - threadReadSize(shown.Question))
	return shown
}

// work says in one line how much a turn did, and names the files it changed.
func (t overviewTurn) work(directory string) string {
	if t.calls == 0 {
		return ""
	}
	line := fmt.Sprintf("%d tool calls", t.calls)
	if t.calls == 1 {
		line = "1 tool call"
	}
	var names []string
	size := 0
	for _, path := range t.files {
		if relative, err := filepath.Rel(directory, path); err == nil && filepath.IsLocal(relative) {
			path = relative
		}
		if size += len(path); size > threadOverviewFiles && len(names) > 0 {
			break
		}
		names = append(names, path)
	}
	if len(t.files) == 0 {
		return line
	}
	line += "; changed " + strings.Join(names, ", ")
	if more := len(t.files) - len(names); more > 0 {
		line += fmt.Sprintf(" and %d more", more)
	}
	return line
}
