package markdownrender

import (
	"context"
	"errors"
	"testing"

	"github.com/dop251/goja"

	"github.com/egoist/mygo/ui"
)

func TestDocumentFiguresRenderWithoutBrowser(t *testing.T) {
	for _, display := range []bool{false, true} {
		formula, err := RenderMath(`\frac{a}{b}`, display)
		if err != nil || formula.Width <= 0 || formula.Height <= 0 {
			t.Fatalf("formula did not produce native drawing data (display=%v): %v", display, err)
		}
	}
	diagram, err := RenderDiagram(context.Background(), "flowchart LR\nA[Start] --> B[Finish]", DiagramTheme{
		Background: ui.Hex("#faf9f5"), Text: ui.Hex("#151515"), Muted: ui.Hex("#606060"),
		Surface: ui.Hex("#ededed"), Edge: ui.Hex("#8e8e8e"), Accent: ui.Hex("#8656af"),
	})
	if err != nil || diagram.Width <= 0 || diagram.Height <= 0 {
		t.Fatalf("diagram did not produce native drawing data: %v", err)
	}
	for _, label := range diagram.labels {
		if label.text == "Finish" {
			return
		}
	}
	t.Fatal("diagram lost the label of the destination node")
}

// Leaving a Chat must stop its formula and leave the shared engine available
// for the next visible formula.
func TestCancelledFigureReleasesSharedRenderer(t *testing.T) {
	vm := goja.New()
	started := make(chan struct{})
	if err := vm.Set("started", func() { close(started) }); err != nil {
		t.Fatal(err)
	}
	fn, err := vm.RunString(`(function(value) { if (value === "pending") { started(); for (;;) {} } return value; })`)
	if err != nil {
		t.Fatal(err)
	}
	render, ok := goja.AssertFunction(fn)
	if !ok {
		t.Fatal("test render callback was not callable")
	}
	engine := engine{runtime: vm, render: render}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := engine.svgContext(ctx, "pending"); done <- err }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("abandoned formula still occupied the renderer: %v", err)
	}
	if value, err := engine.svg("next"); err != nil || value != "next" {
		t.Fatalf("next formula was interrupted: %q %v", value, err)
	}
}
