package runtime

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path"
	goruntime "runtime"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

// The source's browser-compatible matcher runs in the already bundled Goja
// interpreter, without Node, filesystem bindings or application callbacks. This
// preserves escaping, negation and case semantics instead of approximating Git.
//
//go:embed embedded_assets/ignore-7.0.6.js
var fileIgnoreSource string
var fileIgnoreProgram struct {
	sync.Once
	program *goja.Program
	err     error
}

type fileIgnoreScope struct {
	base    string
	test    goja.Callable
	matcher goja.Value
	vm      *goja.Runtime
}

func fileIgnoreContext(ctx context.Context, root *os.Root, relative string) ([]fileIgnoreScope, bool, func(), error) {
	fileIgnoreProgram.Do(func() {
		fileIgnoreProgram.program, fileIgnoreProgram.err = goja.Compile("hearth-file-ignore", "var module={exports:{}};\n"+fileIgnoreSource+"\nvar __hearthFileIgnore=module.exports;", false)
	})
	if fileIgnoreProgram.err != nil {
		return nil, false, func() {}, fileIgnoreProgram.err
	}
	vm := goja.New()
	platform := goruntime.GOOS
	if platform == "windows" {
		platform = "win32"
	}
	_ = vm.Set("process", map[string]any{"platform": platform})
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	cleanup := func() { stop() }
	if _, err := vm.RunProgram(fileIgnoreProgram.program); err != nil {
		return nil, false, cleanup, err
	}
	factory, ok := goja.AssertFunction(vm.Get("__hearthFileIgnore"))
	if !ok {
		return nil, false, cleanup, fmt.Errorf("File ignore factory is unavailable")
	}
	scopes := []fileIgnoreScope{}
	parts := []string{}
	if relative != "" {
		parts = strings.Split(relative, "/")
	}
	for depth := 0; depth <= len(parts); depth++ {
		base := strings.Join(parts[:depth], "/")
		if base != "" {
			ignored, err := fileIgnored(scopes, base, true)
			if err != nil {
				return nil, false, cleanup, err
			}
			if ignored {
				return scopes, true, cleanup, nil
			}
		}
		file, err := root.OpenFile(path.Join(base, ".gitignore"), fileReadFlags(), 0)
		if err != nil {
			continue
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1024*1024 {
			_ = file.Close()
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
		_ = file.Close()
		if err != nil || len(raw) > 1024*1024 {
			continue
		}
		matcher, err := factory(goja.Undefined())
		if err != nil {
			return nil, false, cleanup, err
		}
		object := matcher.ToObject(vm)
		add, ok := goja.AssertFunction(object.Get("add"))
		if !ok {
			return nil, false, cleanup, fmt.Errorf("File ignore rules are unavailable")
		}
		if _, err = add(matcher, vm.ToValue(string(raw))); err != nil {
			return nil, false, cleanup, err
		}
		test, ok := goja.AssertFunction(object.Get("test"))
		if !ok {
			return nil, false, cleanup, fmt.Errorf("File ignore matcher is unavailable")
		}
		scopes = append(scopes, fileIgnoreScope{base: base, test: test, matcher: matcher, vm: vm})
	}
	return scopes, false, cleanup, nil
}
func fileIgnored(scopes []fileIgnoreScope, relative string, directory bool) (bool, error) {
	ignored := false
	for _, scope := range scopes {
		local := relative
		if scope.base != "" {
			if !strings.HasPrefix(relative, scope.base+"/") {
				continue
			}
			local = strings.TrimPrefix(relative, scope.base+"/")
		}
		if local == "" {
			continue
		}
		if directory {
			local += "/"
		}
		value, err := scope.test(scope.matcher, scope.vm.ToValue(local))
		if err != nil {
			return false, err
		}
		result := value.ToObject(scope.vm)
		if result.Get("ignored").ToBoolean() {
			ignored = true
		} else if result.Get("unignored").ToBoolean() {
			ignored = false
		}
	}
	return ignored, nil
}
