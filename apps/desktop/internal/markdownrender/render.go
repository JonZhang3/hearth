// Package markdownrender converts document figures into SVG without a browser.
package markdownrender

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/dop251/goja"
)

//go:embed mathjax.js.gz
var mathBundle []byte

//go:embed pele.js.gz
var diagramBundle []byte

type engine struct {
	mu         sync.Mutex
	bundle     []byte
	expression string
	runtime    *goja.Runtime
	render     goja.Callable
	initErr    error
}

var mathEngine = engine{bundle: mathBundle, expression: "MayoiMath.render"}
var diagramEngine = engine{bundle: diagramBundle, expression: `(function(source, measure) {
	Pele.forgetTextWidths();
	return Pele.render(source, {measurer: {width: function(text, size, style) {
        if (typeof measure === "function") return measure(String(text), Number(size), Number(style) || 0);
		return Array.from(String(text)).reduce(function(w,c) { return w + (c.charCodeAt(0) >= 0x2e80 ? 1 : 0.57); }, 0) * size;
	}}}).svg;
})`}

func (e *engine) initialize() error {
	reader, err := gzip.NewReader(bytes.NewReader(e.bundle))
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	source, err := io.ReadAll(io.LimitReader(reader, 16<<20))
	if err != nil {
		return err
	}
	if len(source) == 16<<20 {
		return errors.New("renderer bundle exceeds size limit")
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(1024)
	if _, err := vm.RunString(string(source)); err != nil {
		return err
	}
	value, err := vm.RunString(e.expression)
	if err != nil {
		return err
	}
	fn, ok := goja.AssertFunction(value)
	if !ok {
		return errors.New("renderer export is missing")
	}
	e.runtime, e.render = vm, fn
	return nil
}

func (e *engine) svg(args ...any) (string, error) {
	return e.svgContext(context.Background(), args...)
}

func (e *engine) svgContext(ctx context.Context, args ...any) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if e.runtime == nil && e.initErr == nil {
		e.initErr = e.initialize()
	}
	if e.initErr != nil {
		return "", e.initErr
	}
	values := make([]goja.Value, len(args))
	for i, arg := range args {
		values[i] = e.runtime.ToValue(arg)
	}
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	finished := make(chan struct{})
	stop := context.AfterFunc(runCtx, func() {
		e.runtime.Interrupt(runCtx.Err())
		close(finished)
	})
	value, err := e.render(goja.Undefined(), values...)
	if !stop() {
		<-finished
	}
	e.runtime.ClearInterrupt()
	if runCtx.Err() != nil {
		return "", runCtx.Err()
	}
	if err != nil {
		return "", err
	}
	svg := value.String()
	if len(svg) > 4<<20 {
		return "", errors.New("rendered figure exceeds size limit")
	}
	return svg, nil
}
