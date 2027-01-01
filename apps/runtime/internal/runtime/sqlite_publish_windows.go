package runtime

import "golang.org/x/sys/windows"

func publishSQLiteDatabase(staged, path string) error {
	from, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Leaving out MOVEFILE_REPLACE_EXISTING makes a competing publish fail.
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
