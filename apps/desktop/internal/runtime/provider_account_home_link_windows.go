//go:build windows

package runtime

import (
	"encoding/binary"
	"os"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// createAccountLink links a shared entry. Windows refuses symbolic links without
// Developer Mode, so a directory falls back to a junction, which needs no
// privilege. Junctions only link directories on local volumes.
func createAccountLink(target, link string) error {
	err := os.Symlink(target, link)
	if err == nil {
		return nil
	}
	if info, statErr := os.Stat(target); statErr != nil || !info.IsDir() {
		return err
	}
	return createJunction(target, link)
}

const (
	ioReparseTagMountPoint = 0xA0000003
	fsctlSetReparsePoint   = 0x000900A4
)

func createJunction(target, link string) (err error) {
	if err := os.Mkdir(link, 0o777); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(link)
		}
	}()
	path, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	substitute := utf16.Encode([]rune(`\??\` + target))
	printed := utf16.Encode([]rune(target))
	// MountPointReparseBuffer: four offsets and lengths, then both names,
	// each followed by a NUL.
	pathBytes := (len(substitute) + 1 + len(printed) + 1) * 2
	data := make([]byte, 8+8+pathBytes)
	binary.LittleEndian.PutUint32(data[0:], ioReparseTagMountPoint)
	binary.LittleEndian.PutUint16(data[4:], uint16(8+pathBytes))
	binary.LittleEndian.PutUint16(data[8:], 0)
	binary.LittleEndian.PutUint16(data[10:], uint16(len(substitute)*2))
	binary.LittleEndian.PutUint16(data[12:], uint16((len(substitute)+1)*2))
	binary.LittleEndian.PutUint16(data[14:], uint16(len(printed)*2))
	offset := 16
	for _, unit := range substitute {
		binary.LittleEndian.PutUint16(data[offset:], unit)
		offset += 2
	}
	offset += 2
	for _, unit := range printed {
		binary.LittleEndian.PutUint16(data[offset:], unit)
		offset += 2
	}
	var returned uint32
	return windows.DeviceIoControl(handle, fsctlSetReparsePoint, &data[0], uint32(len(data)), nil, 0, &returned, nil)
}
