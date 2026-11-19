package markdownrender

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDocumentFiguresRenderWithoutBrowser(t *testing.T) {
	for _, display := range []bool{false, true} {
		formula, err := RenderMath(`\frac{a}{b}`, display)
		if err != nil || formula.Width <= 0 || formula.Height <= 0 {
			t.Fatalf("formula did not produce native drawing data (display=%v): %v", display, err)
		}
	}
	diagram, err := RenderDiagram("flowchart LR\nA[Start] --> B[Finish]", DiagramTheme{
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
