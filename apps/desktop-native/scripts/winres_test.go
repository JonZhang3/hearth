package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Windows packaging must link every image from the Native icon at both target architectures.
func TestPackagedWindowsResources(t *testing.T) {
	ico, err := os.ReadFile(filepath.Join("..", "assets", "Hearth.ico"))
	if err != nil {
		t.Fatal(err)
	}
	version, err := desktopVersion(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for arch, machine := range map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64} {
		raw, err := windowsResourceObject(ico, version, arch)
		if err != nil {
			t.Fatal(err)
		}
		obj, err := pe.NewFile(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		section := obj.Section(".rsrc")
		if obj.Machine != machine || section == nil {
			t.Fatalf("invalid resources for %s", arch)
		}
		data, err := section.Data()
		if err != nil {
			t.Fatal(err)
		}
		count := int(binary.LittleEndian.Uint16(ico[4:]))
		if len(section.Relocs) != count+2 {
			t.Fatalf("%s: missing icon, group or version relocation", arch)
		}
		sig := bytes.Index(data, []byte{0xbd, 0x04, 0xef, 0xfe})
		if sig < 0 || sig+24 > len(data) {
			t.Fatal("missing VS_FIXEDFILEINFO")
		}
		ms, ls := binary.LittleEndian.Uint32(data[sig+8:]), binary.LittleEndian.Uint32(data[sig+12:])
		if got := fmt.Sprintf("%d.%d.%d", ms>>16, ms&0xffff, ls>>16); got != version {
			t.Fatalf("Windows file version %s, want %s", got, version)
		}
		for i := range count {
			entry := ico[6+i*16:]
			off := binary.LittleEndian.Uint32(entry[12:])
			size := binary.LittleEndian.Uint32(entry[8:])
			if !bytes.Contains(data, ico[off:off+size]) {
				t.Fatalf("%s: missing icon %d", arch, i)
			}
		}
	}
}
