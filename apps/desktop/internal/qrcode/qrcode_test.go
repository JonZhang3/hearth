package qrcode

import (
	"strings"
	"testing"

	encoder "github.com/skip2/go-qrcode"
)

// A phone reads the code by the middle of each module. However the modules are
// drawn and colored, those have to stay clearly dark or light.
func TestEveryModuleCanBeRead(t *testing.T) {
	for _, text := range []string{"HEARTH:", "HEARTH:" + strings.Repeat("K7$%", 20), "HEARTH:" + strings.Repeat("9Z-Q", 60)} {
		code, err := encoder.New(text, encoder.Medium)
		if err != nil {
			t.Fatal(err)
		}
		code.DisableBorder = true
		modules := code.Bitmap()
		picture, err := Draw(text)
		if err != nil {
			t.Fatal(err)
		}
		const pixels = 1000
		drawn := picture.Image(pixels, pixels, nil)
		_, edge := sparks(len(modules), text)
		scale := pixels / (float64(len(modules)) + 2*edge)
		for y, row := range modules {
			for x, dark := range row {
				// The marks in the corners are found by their proportions instead.
				if (x < eyeSize || x >= len(row)-eyeSize) && y < eyeSize || x < eyeSize && y >= len(row)-eyeSize {
					continue
				}
				at := drawn.RGBAAt(int((float64(x)+.5+edge)*scale), int((float64(y)+.5+edge)*scale))
				// How light it is on the white ground, from 0 to 255.
				light := (299*int(at.R)+587*int(at.G)+114*int(at.B))/1000 + 255 - int(at.A)
				if dark && light > 160 || !dark && light < 225 {
					t.Fatalf("%d letters: the module %d, %d is dark=%v but drawn with %d", len(text), x, y, dark, light)
				}
			}
		}
	}
}
