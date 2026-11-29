package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// writeWindowsResources writes the application icon and version into a .syso
// next to the hearth main package, which the Go linker links into the
// executable. The caller removes it after the build.
func writeWindowsResources(root, version string) (string, error) {
	ico, err := os.ReadFile(filepath.Join(root, appIconDir, "Hearth.ico"))
	if err != nil {
		return "", err
	}
	syso, err := windowsResourceObject(ico, version, runtime.GOARCH)
	if err != nil {
		return "", fmt.Errorf("Windows resources: %w", err)
	}
	path := filepath.Join(root, desktopDir, "cmd/workbench", "hearth_windows_"+runtime.GOARCH+".syso")
	return path, os.WriteFile(path, syso, 0644)
}

// windowsResourceObject builds a COFF object whose .rsrc section holds the images
// of an .ico as RT_ICON 1..n and their directory as RT_GROUP_ICON 1, alongside RT_VERSION 1.
func windowsResourceObject(ico []byte, version, goarch string) ([]byte, error) {
	arch, ok := map[string]struct{ machine, relocation uint16 }{
		"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
		"arm64": {0xAA64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
		"386":   {0x014C, 0x0007}, // IMAGE_REL_I386_DIR32NB
	}[goarch]
	if !ok {
		return nil, fmt.Errorf("no Windows resources for %s", goarch)
	}
	le := binary.LittleEndian
	if len(ico) < 6 || le.Uint16(ico[2:]) != 1 {
		return nil, errors.New("not an icon file")
	}
	count := int(le.Uint16(ico[4:]))
	if count == 0 || len(ico) < 6+16*count {
		return nil, errors.New("truncated icon directory")
	}
	// A group icon directory repeats the .ico directory with resource IDs in
	// place of file offsets.
	images := make([][]byte, count)
	var group bytes.Buffer
	group.Write(ico[:6])
	for i := range count {
		entry := ico[6+16*i : 22+16*i]
		size, offset := le.Uint32(entry[8:]), le.Uint32(entry[12:])
		if uint64(offset)+uint64(size) > uint64(len(ico)) {
			return nil, errors.New("truncated icon image")
		}
		images[i] = ico[offset : offset+size]
		group.Write(entry[:12])
		_ = binary.Write(&group, le, uint16(i+1))
	}

	// Resource directories: type -> id -> language, then data entries, then
	// data. Data entries hold relative virtual addresses, so each needs a
	// relocation against the section.
	versionInfo, err := windowsVersionInfo(version)
	if err != nil {
		return nil, err
	}
	const rtIcon, rtGroupIcon, rtVersion, langENUS = 3, 14, 16, 0x0409
	types := []struct {
		id    uint32
		items [][]byte
	}{{rtIcon, images}, {rtGroupIcon, [][]byte{group.Bytes()}}, {rtVersion, [][]byte{versionInfo}}}
	dirSize := func(n int) int { return 16 + 8*n }
	size, total := dirSize(len(types)), 0
	for _, t := range types {
		size += dirSize(len(t.items)) + len(t.items)*dirSize(1)
		total += len(t.items)
	}
	entriesAt := size
	dataAt := entriesAt + 16*total
	raw := make([]byte, dataAt)
	var data bytes.Buffer
	var relocs []uint32
	le.PutUint16(raw[14:], uint16(len(types)))
	next, entry := dirSize(len(types)), entriesAt
	for i, t := range types {
		le.PutUint32(raw[16+8*i:], t.id)
		le.PutUint32(raw[20+8*i:], uint32(next)|0x80000000)
		idDir := next
		le.PutUint16(raw[idDir+14:], uint16(len(t.items)))
		next += dirSize(len(t.items))
		for j, item := range t.items {
			le.PutUint32(raw[idDir+16+8*j:], uint32(j+1))
			le.PutUint32(raw[idDir+20+8*j:], uint32(next)|0x80000000)
			le.PutUint16(raw[next+14:], 1)
			le.PutUint32(raw[next+16:], langENUS)
			le.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)
			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len()))
			le.PutUint32(raw[entry+4:], uint32(len(item)))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data.Write(item)
		}
	}
	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)
	_ = binary.Write(&out, le, struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{arch.machine, 1, 0, uint32(symbolsAt), 1, 0, 0})
	_ = binary.Write(&out, le, struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})
	out.Write(raw)
	for _, r := range relocs {
		_ = binary.Write(&out, le, r)         // VirtualAddress
		_ = binary.Write(&out, le, uint32(0)) // symbol 0: the section
		_ = binary.Write(&out, le, arch.relocation)
	}
	// The section symbol, then an empty string table.
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, le, uint32(0)) // Value
	_ = binary.Write(&out, le, uint16(1)) // SectionNumber
	_ = binary.Write(&out, le, uint16(0)) // Type
	out.Write([]byte{3, 0})               // IMAGE_SYM_CLASS_STATIC, no aux symbols
	_ = binary.Write(&out, le, uint32(4))
	return out.Bytes(), nil
}

// windowsVersionInfo encodes VS_VERSION_INFO and its language-independent
// VS_FIXEDFILEINFO value, used by GetFileVersionInfo on the linked executable.
func windowsVersionInfo(version string) ([]byte, error) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid version %q", version)
	}
	var fields [3]uint32
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid Windows version %q: %w", version, err)
		}
		fields[i] = uint32(n)
	}
	ms, ls := fields[0]<<16|fields[1], fields[2]<<16
	le := binary.LittleEndian
	data := make([]byte, 6)
	for _, ch := range "VS_VERSION_INFO\x00" {
		data = le.AppendUint16(data, uint16(ch))
	}
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	fixed := [...]uint32{0xfeef04bd, 0x10000, ms, ls, ms, ls, 0x3f, 0, 0x40004, 1, 0, 0, 0}
	for _, v := range fixed {
		data = le.AppendUint32(data, v)
	}
	le.PutUint16(data, uint16(len(data)))
	le.PutUint16(data[2:], uint16(4*len(fixed)))
	return data, nil
}
