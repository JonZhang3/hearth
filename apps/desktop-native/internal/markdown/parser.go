// Package markdown shares the desktop Chat grammar without a Node.js runtime.
package markdown

import (
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/dop251/goja"
	"sync"
)

//go:embed parser.js
var source string
var program = sync.OnceValues(func() (*goja.Program, error) { return goja.Compile("hearth-markdown.js", source, false) })

// Node is the original mdast presentation tree. Source positions retain stable
// block identities as the final streaming block grows.
type Node struct {
	Raw        string   `json:"raw,omitempty"`
	Type       string   `json:"type"`
	Value      string   `json:"value,omitempty"`
	URL        string   `json:"url,omitempty"`
	Title      string   `json:"title,omitempty"`
	Alt        string   `json:"alt,omitempty"`
	Lang       string   `json:"lang,omitempty"`
	Depth      int      `json:"depth,omitempty"`
	Ordered    bool     `json:"ordered,omitempty"`
	Start      int      `json:"start,omitempty"`
	Checked    *bool    `json:"checked,omitempty"`
	Identifier string   `json:"identifier,omitempty"`
	Align      []string `json:"align,omitempty"`
	Children   []Node   `json:"children,omitempty"`
	Position   struct {
		Start struct {
			Offset int `json:"offset"`
		} `json:"start"`
		End struct {
			Offset int `json:"offset"`
		} `json:"end"`
	} `json:"position"`
}

// Parser serializes the embedded engine; parsed nodes no longer retain JS state.
type Parser struct {
	mu    sync.Mutex
	vm    *goja.Runtime
	parse goja.Callable
}

func (p *Parser) Parse(text string) (*Node, error) {
	if len(text) > 4*1024*1024 {
		return nil, errors.New("Markdown content exceeds the message limit")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.vm == nil {
		compiled, err := program()
		if err != nil {
			return nil, err
		}
		vm := goja.New()
		// Debug libraries inspect console even with logging disabled. Keep Provider
		// text inside this parser; it must never enter process logs.
		quiet := func(goja.FunctionCall) goja.Value { return goja.Undefined() }
		_ = vm.Set("console", map[string]any{"log": quiet, "debug": quiet, "info": quiet, "warn": quiet, "error": quiet})
		if _, err = vm.RunProgram(compiled); err != nil {
			return nil, err
		}
		fn, ok := goja.AssertFunction(vm.Get("hearthParseMarkdown"))
		if !ok {
			return nil, errors.New("Markdown parser is unavailable")
		}
		p.vm, p.parse = vm, fn
	}
	value, err := p.parse(goja.Undefined(), p.vm.ToValue(text))
	if err != nil {
		return nil, err
	}
	var root Node
	if err = json.Unmarshal([]byte(value.String()), &root); err != nil {
		return nil, err
	}
	return &root, nil
}
