package runtime

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/ebitengine/purego"
)

// ICU is also the original JavaScript runtime's collation engine. Use the
// platform library rather than older Go collation tables for provider ordering.
var providerICU struct {
	once    sync.Once
	err     error
	open    func(string, *int32) uintptr
	close   func(uintptr)
	compare func(uintptr, *uint16, int32, *uint16, int32) int32
}

func newProviderCollation(locale string) (func(string, string) int, func(), error) {
	providerICU.once.Do(func() {
		library, err := purego.Dlopen("/usr/lib/libicucore.A.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			providerICU.err = err
			return
		}
		// Keep the loaded library alive for the process; only collators are per call.
		for name, target := range map[string]any{"ucol_open": &providerICU.open, "ucol_close": &providerICU.close, "ucol_strcoll": &providerICU.compare} {
			symbol, err := purego.Dlsym(library, name)
			if err != nil {
				providerICU.err = err
				return
			}
			purego.RegisterFunc(target, symbol)
		}
	})
	if providerICU.err != nil {
		return nil, nil, providerICU.err
	}
	if strings.ContainsRune(locale, 0) {
		return nil, nil, fmt.Errorf("invalid collation locale")
	}
	var status int32
	handle := providerICU.open(locale, &status)
	if status > 0 || handle == 0 {
		return nil, nil, fmt.Errorf("ICU collation initialization failed: %d", status)
	}
	compare := func(left, right string) int {
		l, r := utf16.Encode([]rune(left)), utf16.Encode([]rune(right))
		// ICU permits zero-length input but requires a non-null string pointer.
		ll, rl := len(l), len(r)
		l = append(l, 0)
		r = append(r, 0)
		return int(providerICU.compare(handle, &l[0], int32(ll), &r[0], int32(rl)))
	}
	return compare, func() { providerICU.close(handle) }, nil
}
