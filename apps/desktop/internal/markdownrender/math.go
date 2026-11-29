package markdownrender

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

var mathSize = regexp.MustCompile(`\s(width|height)="[^"]*"`)

// RenderMath resolves MathJax's em-based dimensions to paths and native metrics.
func RenderMath(source string, display bool) (*Figure, error) {
	return RenderMathContext(context.Background(), source, display)
}

// RenderMathContext stops in-flight typesetting when the result has no owner.
func RenderMathContext(ctx context.Context, source string, display bool) (*Figure, error) {
	raw, err := mathEngine.svgContext(ctx, source, display)
	if err != nil {
		return nil, err
	}
	if strings.Contains(raw, "data-mjx-error=") || strings.Contains(raw, "<text") {
		return nil, errors.New("formula could not be typeset")
	}
	shape := svgViewBox.FindStringSubmatch(raw)
	if len(shape) != 2 {
		return nil, errors.New("formula view box is missing")
	}
	box := strings.Fields(shape[1])
	if len(box) != 4 {
		return nil, errors.New("invalid formula view box")
	}
	var v [4]float64
	for i, part := range box {
		v[i], err = strconv.ParseFloat(part, 64)
		if err != nil {
			return nil, err
		}
	}
	end := strings.IndexByte(raw, '>')
	if end < 0 || v[2] <= 0 || v[3] <= 0 {
		return nil, errors.New("invalid formula dimensions")
	}
	root := mathSize.ReplaceAllString(raw[:end], "")
	root += ` width="` + box[2] + `" height="` + box[3] + `"`
	svg, err := ui.ParseSVG([]byte(root + raw[end:]))
	if err != nil {
		return nil, err
	}
	return &Figure{svg: svg, Width: float32(v[2] / 1000), Height: float32(v[3] / 1000),
		Ascent: float32(max(0, -v[1]) / 1000), Depth: float32(max(0, v[1]+v[3]) / 1000)}, nil
}
