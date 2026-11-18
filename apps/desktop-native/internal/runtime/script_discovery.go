package runtime

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/dop251/goja"
)

//go:generate bun ../../scripts/generate-script-discovery.ts
//go:embed assets/script-discovery.js
var scriptDiscoverySource string
var scriptDiscoveryProgram struct {
	sync.Once
	program *goja.Program
	err     error
}

// DiscoverScriptCommands executes the original, bundled read-only discovery rules
// in an isolated pure-Go interpreter. No Node.js, shell, project code, network or
// module loader is available. The host exposes only bounded Workspace reads.
func DiscoverScriptCommands(ctx context.Context, rootPath string) (*c.ScriptDiscoverResult, error) {
	return discoverScriptCommands(ctx, rootPath, runtime.GOOS)
}
func discoverScriptCommands(ctx context.Context, rootPath, platform string) (*c.ScriptDiscoverResult, error) {
	rootPath, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return nil, err
	}
	rootPath, err = filepath.Abs(rootPath)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	scriptDiscoveryProgram.Do(func() {
		scriptDiscoveryProgram.program, scriptDiscoveryProgram.err = goja.Compile("hearth-script-discovery", scriptDiscoverySource, false)
	})
	if scriptDiscoveryProgram.err != nil {
		return nil, scriptDiscoveryProgram.err
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(4096)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()
	files := map[int]*os.File{}
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	nextFile := 0
	fail := func(err error) {
		object := vm.NewGoError(err)
		if errors.Is(err, os.ErrNotExist) {
			_ = object.Set("code", "ENOENT")
		} else if errors.Is(err, os.ErrPermission) {
			_ = object.Set("code", "EACCES")
		}
		panic(object)
	}
	relative := func(p string) string {
		if err := ctx.Err(); err != nil {
			fail(err)
		}
		rel, err := filepath.Rel(rootPath, p)
		if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			fail(errors.New("path escapes the Workspace"))
		}
		return rel
	}
	statValue := func(info os.FileInfo) map[string]any {
		return map[string]any{"size": info.Size(), "file": info.Mode().IsRegular(), "directory": info.IsDir(), "symlink": info.Mode()&os.ModeSymlink != 0}
	}
	pathCall := func(posix bool, op string, args []string) any {
		if len(args) == 0 {
			return "."
		}
		clean, base, dir, join, absolute, rel := filepath.Clean, filepath.Base, filepath.Dir, filepath.Join, filepath.IsAbs, filepath.Rel
		if posix {
			clean, base, dir, join, absolute = path.Clean, path.Base, path.Dir, path.Join, path.IsAbs
		}
		switch op {
		case "normalize":
			return clean(args[0])
		case "join":
			return join(args...)
		case "basename":
			value := base(args[0])
			if len(args) > 1 {
				value = strings.TrimSuffix(value, args[1])
			}
			return value
		case "dirname":
			return dir(args[0])
		case "isAbsolute":
			return absolute(args[0])
		case "relative":
			if len(args) > 1 {
				value, err := rel(args[0], args[1])
				if err != nil {
					fail(err)
				}
				if value == "." {
					return ""
				}
				if posix {
					return filepath.ToSlash(value)
				}
				return value
			}
		case "resolve":
			current := ""
			for _, p := range args {
				if absolute(p) {
					current = p
				} else {
					current = join(current, p)
				}
			}
			result, err := filepath.Abs(current)
			if err != nil {
				fail(err)
			}
			return result
		}
		fail(fmt.Errorf("unsupported path operation %s", op))
		return nil
	}
	host := map[string]any{
		"sep":    string(filepath.Separator),
		"path":   func(op string, args []string) any { return pathCall(false, op, args) },
		"posix":  func(op string, args []string) any { return pathCall(true, op, args) },
		"sha256": func(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) },
		"encode": func(text string) []byte { return []byte(text) },
		"decode": func(data []byte) string { return strings.ToValidUTF8(string(data), "\ufffd") },
		"realpath": func(p string) string {
			relative(p)
			canonical, err := filepath.EvalSymlinks(p)
			if err != nil {
				fail(err)
			}
			relative(canonical)
			return canonical
		},
		"stat": func(p string) map[string]any {
			info, err := root.Lstat(relative(p))
			if err != nil {
				fail(err)
			}
			return statValue(info)
		},
		"readdir": func(p string) []map[string]any {
			dir, err := root.Open(relative(p))
			if err != nil {
				fail(err)
			}
			defer func() { _ = dir.Close() }()
			entries, err := dir.ReadDir(-1)
			if err != nil {
				fail(err)
			}
			values := make([]map[string]any, 0, len(entries))
			for _, entry := range entries {
				values = append(values, map[string]any{"name": entry.Name(), "directory": entry.IsDir(), "file": entry.Type().IsRegular(), "symlink": entry.Type()&os.ModeSymlink != 0})
			}
			return values
		},
		"open": func(p string) int {
			f, err := root.Open(relative(p))
			if err != nil {
				fail(err)
			}
			info, err := f.Stat()
			if err != nil {
				_ = f.Close()
				fail(err)
			}
			if !info.Mode().IsRegular() {
				_ = f.Close()
				fail(errors.New("discovery reads only regular files"))
			}
			nextFile++
			files[nextFile] = f
			return nextFile
		},
		"fstat": func(id int) map[string]any {
			f := files[id]
			if f == nil {
				fail(os.ErrClosed)
			}
			info, err := f.Stat()
			if err != nil {
				fail(err)
			}
			return statValue(info)
		},
		"read": func(id, length int, position int64) []byte {
			if err := ctx.Err(); err != nil {
				fail(err)
			}
			if length < 0 || length > 1024*1024+1 || position < 0 {
				fail(errors.New("read exceeds discovery limit"))
			}
			f := files[id]
			if f == nil {
				fail(os.ErrClosed)
			}
			buffer := make([]byte, length)
			n, err := f.ReadAt(buffer, position)
			if err != nil && err != io.EOF {
				fail(err)
			}
			return buffer[:n]
		},
		"close": func(id int) {
			if f := files[id]; f != nil {
				delete(files, id)
				if err := f.Close(); err != nil {
					fail(err)
				}
			}
		},
	}
	if err := vm.Set("__hearthHost", host); err != nil {
		return nil, err
	}
	// Only encoding helpers used by the original parsers are supplied; these do
	// not load modules or expose any Node.js APIs beyond the explicit read bridge.
	_, err = vm.RunString(`
 globalThis.process = {platform:"` + platform + `", env:{}};
 globalThis.TextEncoder = class {encode(text){return new Uint8Array(__hearthHost.encode(String(text)))}};
 globalThis.TextDecoder = class {decode(value){return __hearthHost.decode(Array.from(value))}};
 globalThis.Buffer = class extends Uint8Array {
  static alloc(size){return new Buffer(size)}
  static isBuffer(value){return value instanceof Buffer}
  toString(){return __hearthHost.decode(Array.from(this))}
 };
 `)
	if err != nil {
		return nil, err
	}
	if _, err = vm.RunProgram(scriptDiscoveryProgram.program); err != nil {
		return nil, err
	}
	discover, ok := goja.AssertFunction(vm.Get("__hearthDiscover"))
	if !ok {
		return nil, errors.New("discovery entrypoint missing")
	}
	value, err := discover(goja.Undefined(), vm.ToValue(rootPath), vm.ToValue(platform))
	if err != nil {
		return nil, err
	}
	promise, ok := value.Export().(*goja.Promise)
	if !ok {
		return nil, errors.New("discovery did not return a promise")
	}
	if promise.State() != goja.PromiseStateFulfilled {
		return nil, fmt.Errorf("discovery failed: %s", promise.Result().String())
	}
	// Export through JSON to preserve the same DTO boundary as the original RPC.
	encode, ok := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	if !ok {
		return nil, errors.New("missing JSON encoder")
	}
	jsonValue, err := encode(goja.Undefined(), promise.Result())
	if err != nil {
		return nil, err
	}
	var result c.ScriptDiscoverResult
	if err = json.Unmarshal([]byte(jsonValue.String()), &result); err != nil {
		return nil, err
	}
	return &result, nil
}
