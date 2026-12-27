package main

import (
	"image"
	"image/color"
	"testing"
)

// A picture's name can come from a website or an agent, and the copy is opened
// in the default application: it must never be a program or leave its folder.
func TestPictureNameIsAlwaysAPicture(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	for name, want := range map[string]string{
		"photo.JPG":          "photo.JPG",
		"setup.exe":          "setup.exe.png",
		"run.desktop":        "run.desktop.png",
		"../../etc/shot.png": "shot.png",
		`C:\temp\shot.png`:   "shot.png",
		"a:b?.png":           "a_b_.png",
		"":                   "image.png",
		"..":                 "image.png",
	} {
		if got := pictureName(name, png); got != want {
			t.Errorf("pictureName(%q) = %q, want %q", name, got, want)
		}
	}
}

// A phone stores a portrait photo on its side. The clipboard carries no EXIF
// orientation, so the copied picture must already be upright.
func TestUprightPictureTurnsAPhoto(t *testing.T) {
	stored := image.NewRGBA(image.Rect(0, 0, 3, 2))
	mark := color.RGBA{R: 255, A: 255}
	stored.Set(0, 0, mark)
	// Where the stored top left corner belongs, by EXIF orientation.
	for orientation, corner := range map[int]image.Point{
		1: {X: 0, Y: 0}, 2: {X: 2, Y: 0}, 3: {X: 2, Y: 1}, 4: {X: 0, Y: 1},
		5: {X: 0, Y: 0}, 6: {X: 1, Y: 0}, 7: {X: 1, Y: 2}, 8: {X: 0, Y: 2},
	} {
		upright := uprightPicture(stored, orientation)
		if turned := upright.Bounds().Dx() == 2; turned != (orientation >= 5) || upright.At(corner.X, corner.Y) != mark {
			t.Errorf("orientation %d is not upright", orientation)
		}
	}
}
