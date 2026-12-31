package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// The app can only explain these failures when their codes survive the RPC.
func TestFileFailuresKeepTheirCause(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	if err := os.WriteFile(path, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// No sharing, as an editor that locks its document does.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.ReadFile(path)
	if closeErr := windows.CloseHandle(handle); closeErr != nil {
		t.Fatal(closeErr)
	}
	if code := sqliteWriteErrorCode(errors.Join(errors.New("save"), err)); code != "FILE_IN_USE" {
		t.Errorf("code of a file in use = %s (%v)", code, err)
	}
	if err := os.Rename(path, filepath.Join(root, "a?b")); sqliteWriteErrorCode(err) != "FILE_NAME_INVALID" {
		t.Errorf("code of a forbidden name = %s (%v)", sqliteWriteErrorCode(err), err)
	}
}
