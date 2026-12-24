package browser

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The parts of <sys/proc_info.h> that name a process's sockets.
const (
	procListFDs       = 1
	procFDSocketInfo  = 3
	procFDTypeSocket  = 2
	socketKindTCP     = 2
	socketInfoSize    = 792
	socketKindOffset  = 256
	socketPeerOffset  = 264
	socketLocalOffset = 268
	procPathSize      = 4096
)

type procFD struct {
	fd   int32
	kind uint32
}

type procCalls struct {
	children func(parent int32, pids *int32, size int32) int32
	info     func(pid, flavor int32, arg uint64, fds *procFD, size int32) int32
	socket   func(pid, fd, flavor int32, info *byte, size int32) int32
	path     func(pid int32, path *byte, size uint32) int32
}

var libproc = sync.OnceValue(func() *procCalls {
	library, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	calls := &procCalls{}
	for name, call := range map[string]any{
		"proc_listchildpids": &calls.children, "proc_pidinfo": &calls.info, "proc_pidfdinfo": &calls.socket, "proc_pidpath": &calls.path,
	} {
		symbol, err := purego.Dlsym(library, name)
		if err != nil {
			return nil
		}
		purego.RegisterFunc(call, symbol)
	}
	return calls
})

// browserSocket looks for the connection among the sockets of this process and
// of the CEF helpers it started, which run from the bundle's Frameworks.
func browserSocket(from, to int) bool {
	calls := libproc()
	if calls == nil {
		return false
	}
	self := int32(os.Getpid())
	if calls.holds(self, from, to) {
		return true
	}
	helpers := filepath.Join(filepath.Dir(filepath.Dir(calls.executable(self))), "Frameworks") + "/"
	children := make([]int32, 1024)
	count := calls.children(self, &children[0], int32(len(children)*4))
	for _, pid := range children[:min(max(int(count), 0), len(children))] {
		if strings.HasPrefix(calls.executable(pid), helpers) && calls.holds(pid, from, to) {
			return true
		}
	}
	return false
}

func (p *procCalls) executable(pid int32) string {
	path := make([]byte, procPathSize)
	size := p.path(pid, &path[0], uint32(len(path)))
	return string(path[:max(size, 0)])
}

func (p *procCalls) holds(pid int32, from, to int) bool {
	size := p.info(pid, procListFDs, 0, nil, 0)
	if size <= 0 {
		return false
	}
	entry := int32(unsafe.Sizeof(procFD{}))
	fds := make([]procFD, size/entry+16) // Room for those opened meanwhile.
	size = p.info(pid, procListFDs, 0, &fds[0], int32(len(fds))*entry)
	info := make([]byte, socketInfoSize)
	port := func(offset int) int { return int(binary.BigEndian.Uint16(info[offset:])) }
	for _, fd := range fds[:max(size, 0)/entry] {
		if fd.kind == procFDTypeSocket && p.socket(pid, fd.fd, procFDSocketInfo, &info[0], socketInfoSize) == socketInfoSize &&
			binary.LittleEndian.Uint32(info[socketKindOffset:]) == socketKindTCP && port(socketLocalOffset) == from && port(socketPeerOffset) == to {
			return true
		}
	}
	return false
}
