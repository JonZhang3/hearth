package platform

import (
	"net/url"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

// gnomeCopiedFiles is the format Nautilus and its forks (Nemo, Caja) paste
// files from. Other file managers read the URI list.
const gnomeCopiedFiles transfer.Format = "x-special/gnome-copied-files"

// CopyNativeFile publishes the standard desktop file-paste representations.
func CopyNativeFile(path string) error {
	fileURL := (&url.URL{Scheme: "file", Path: path}).String()
	return mygo.Clipboard.Write(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.FileList, []byte(fileURL+"\r\n")),
		transfer.Bytes(gnomeCopiedFiles, []byte("copy\n"+fileURL)),
	)))
}
