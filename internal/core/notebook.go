package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// Notebook retains fields owned by Jupyter and third-party kernels when editing a cell.
type Notebook struct {
	root  map[string]json.RawMessage
	Cells []NotebookCell
}
type NotebookCell map[string]json.RawMessage

func ParseNotebook(source string) (*Notebook, error) {
	doc := &Notebook{}
	if json.Unmarshal([]byte(source), &doc.root) != nil || json.Unmarshal(doc.root["cells"], &doc.Cells) != nil || doc.Cells == nil {
		return nil, errors.New("Invalid notebook cells")
	}
	delete(doc.root, "cells") // Cells owns the parsed values.
	for _, cell := range doc.Cells {
		if cell == nil {
			return nil, errors.New("Invalid notebook cell")
		}
	}
	return doc, nil
}

// Snapshot shares immutable raw JSON values while isolating maps and cell order
// so a worker can encode a draft as the UI continues editing.
func (d *Notebook) Snapshot() *Notebook {
	cells := make([]NotebookCell, len(d.Cells))
	for i, cell := range d.Cells {
		cells[i] = maps.Clone(cell)
	}
	return &Notebook{root: maps.Clone(d.root), Cells: cells}
}

func (d *Notebook) Encode() string {
	root := maps.Clone(d.root)
	root["cells"], _ = json.Marshal(d.Cells)
	data, _ := json.MarshalIndent(root, "", " ")
	return string(data)
}
func NotebookText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var lines []string
	if json.Unmarshal(raw, &lines) == nil {
		return strings.Join(lines, "")
	}
	return ""
}
func (cell NotebookCell) Text(key string) string    { return NotebookText(cell[key]) }
func (cell NotebookCell) Set(key string, value any) { cell[key], _ = json.Marshal(value) }

// UniqueCell rejects ambiguous IDs so delayed output cannot attach to another cell.
func (d *Notebook) UniqueCell(id string) int {
	found := -1
	for i, cell := range d.Cells {
		if id != "" && cell.Text("id") == id {
			if found >= 0 {
				return -1
			}
			found = i
		}
	}
	return found
}

var notebookCellID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// SetCellID keeps a format upgrade valid for every cell, including unchanged cells.
func (d *Notebook) SetCellID(index int, id string) {
	d.Cells[index].Set("id", id)
	var major, minor int
	_ = json.Unmarshal(d.root["nbformat"], &major)
	_ = json.Unmarshal(d.root["nbformat_minor"], &minor)
	if major == 4 {
		// Preserve existing unique IDs, including the target of a pending run.
		seen := map[string]bool{id: true}
		for i, cell := range d.Cells {
			if i == index {
				continue
			}
			var existing string
			if json.Unmarshal(cell["id"], &existing) != nil || !notebookCellID.MatchString(existing) || seen[existing] {
				existing = uuid.NewString()
				cell.Set("id", existing)
			}
			seen[existing] = true
		}
	}
	if major == 4 && minor < 5 {
		d.root["nbformat_minor"] = json.RawMessage("5")
	}
}

// NotebookPython separates the selected cell from the code establishing its namespace.
type NotebookPython struct {
	Preamble string `json:"preamble"`
	Code     string `json:"code"`
}

func (d *Notebook) PythonThrough(id string) (NotebookPython, error) {
	index := d.UniqueCell(id)
	if index < 0 || d.Cells[index].Text("cell_type") != "code" {
		return NotebookPython{}, errors.New("Notebook cell changed")
	}
	var code []string
	for _, cell := range d.Cells[:index] {
		if cell.Text("cell_type") == "code" {
			code = append(code, cell.Text("source"))
		}
	}
	return NotebookPython{Preamble: strings.Join(code, "\n\n"), Code: d.Cells[index].Text("source")}, nil
}

// Description reports the kernel and format saved in this file.
func (d *Notebook) Description() string {
	var meta struct {
		Language struct{ Name string } `json:"language_info"`
		Kernel   struct {
			Language string
			Name     string `json:"display_name"`
		} `json:"kernelspec"`
	}
	_ = json.Unmarshal(d.root["metadata"], &meta)
	language := meta.Language.Name
	if language == "" {
		language = meta.Kernel.Language
	}
	if language == "" {
		language = "python"
	}
	parts := []string{language}
	if meta.Kernel.Name != "" && meta.Kernel.Name != language {
		parts = append(parts, meta.Kernel.Name)
	}
	if major, minor := d.root["nbformat"], d.root["nbformat_minor"]; major != nil && minor != nil {
		parts = append(parts, fmt.Sprintf("nbformat %s.%s", major, minor))
	}
	return strings.Join(parts, " · ")
}
