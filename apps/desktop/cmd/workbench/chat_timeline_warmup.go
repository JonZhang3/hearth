package main

import n "github.com/egoist/mygo/ui"

type chatMarkdownWarmupJob struct {
	id, value string
	progress  n.TextWarmup
}

type chatMarkdownWarmup struct {
	direction   int
	width, font float32
	first, last int
	offered     bool
	jobs        [4]chatMarkdownWarmupJob
}

func (w *chatMarkdownWarmup) update(g chatTimelineGeometry, rows []chatTurnRow, header int, width, font float32) {
	w.offered = false
	if !g.ready || g.first > g.last || w.width != width || w.font != font {
		*w = chatMarkdownWarmup{width: width, font: font}
		return
	}
	if w.direction == 0 {
		return
	}
	w.first, w.last = g.first, g.last
	row := g.last + 1
	if w.direction < 0 {
		row = g.first - 1
	}
	previous := w.jobs
	clear(w.jobs[:])
	for i := range w.jobs {
		index := row + i*w.direction - header
		if index < 0 || index >= len(rows) {
			break
		}
		item := rows[index]
		block := item.markdown
		if block == nil || block.plain == "" || item.entry.message.Status == "streaming" || len(item.entry.message.Document) != 0 {
			continue
		}
		job := chatMarkdownWarmupJob{id: block.id, value: block.plain}
		for _, saved := range previous {
			if saved.id == job.id && saved.value == job.value {
				job = saved
				break
			}
		}
		w.jobs[i] = job
	}
}

func (w *chatMarkdownWarmup) offer(row int, template n.Element) {
	if w.offered || row < w.first || row > w.last {
		return
	}
	for i := range w.jobs {
		job := &w.jobs[i]
		if job.id != "" && !job.progress.Done() {
			template.PreparePlainText(job.value, &job.progress)
			w.offered = true
			return
		}
	}
}
