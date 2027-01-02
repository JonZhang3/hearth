// Package hearthconfig reads and edits Hearth's config.toml. The Runtime
// and the Desktop each own some of its tables and edit only those.
package hearthconfig

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// Hearth's config.toml holds settings for several owners: MCP services and
// Provider settings. Each owner edits only its own tables and keeps the rest
// of the file, comments included, as the user wrote it.

// MaxSize bounds the configuration file.
const MaxSize = 8 << 20

var (
	ErrConflict = errors.New("config.toml changed since it was read")
	ErrTooLarge = errors.New("config.toml exceeds 8 MiB")
)

func Read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("cannot read a regular configuration file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open the configuration file")
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, MaxSize+1))
	if err != nil || len(raw) > MaxSize {
		return nil, errors.New("cannot read the configuration file or it exceeds 8 MiB")
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, nil
}

// Replace only the target service expressions. Other tables and comments keep
// their original spelling and position in the file.
func EditTable(raw []byte, prefix []string, entry any) ([]byte, error) {
	var parser unstable.Parser
	parser.Reset(raw)
	var scope []string
	var output bytes.Buffer
	last := 0
	for parser.NextExpression() {
		node := parser.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable && node.Kind != unstable.KeyValue {
			continue
		}
		var keys []string
		var offset int
		iter := node.Key()
		for iter.Next() {
			key := iter.Node()
			if len(keys) == 0 {
				offset = int(key.Raw.Offset)
			}
			keys = append(keys, string(key.Data))
		}
		path := keys
		end := offset
		if node.Kind == unstable.KeyValue {
			path = append(slices.Clone(scope), keys...)
			end = int(node.Raw.Offset + node.Raw.Length)
			if len(path) < len(prefix) && slices.Equal(path, prefix[:len(path)]) {
				if value := node.Value(); value.Kind == unstable.InlineTable {
					return editInlineTable(raw, int(value.Raw.Offset), end, path, prefix[len(path):], entry)
				}
				return nil, errors.New("configuration must use tables for " + strings.Join(prefix, "."))
			}
		} else {
			scope = keys
		}
		if len(path) < len(prefix) || !slices.Equal(path[:len(prefix)], prefix) {
			continue
		}
		start := bytes.LastIndexByte(raw[:offset], '\n') + 1
		if newline := bytes.IndexByte(raw[end:], '\n'); newline >= 0 {
			end += newline + 1
		} else {
			end = len(raw)
		}
		if last == 0 {
			output.Write(raw[:start])
		} else {
			appendSection(&output, raw[last:start])
		}
		last = end
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}
	if last == 0 {
		output.Write(raw)
	} else {
		appendSection(&output, raw[last:])
	}
	if entry != nil {
		value := entry
		for i := len(prefix) - 1; i >= 0; i-- {
			value = map[string]any{prefix[i]: value}
		}
		data, err := toml.Marshal(value)
		if err != nil {
			return nil, err
		}
		// The encoder can emit parent tables that already exist in the document.
		var generated unstable.Parser
		generated.Reset(data)
		section := -1
		for generated.NextExpression() {
			node := generated.Expression()
			if node.Kind != unstable.Table {
				continue
			}
			var keys []string
			iter := node.Key()
			for iter.Next() {
				keys = append(keys, string(iter.Node().Data))
			}
			if slices.Equal(keys, prefix) {
				iter = node.Key()
				iter.Next()
				section = bytes.LastIndexByte(data[:int(iter.Node().Raw.Offset)], '\n') + 1
				break
			}
		}
		if section < 0 {
			return nil, errors.New("cannot encode configuration table " + strings.Join(prefix, "."))
		}
		appendSection(&output, data[section:])
	}
	return output.Bytes(), nil
}

// Keep one blank line at a splice while retaining the contents of both sections.
func appendSection(output *bytes.Buffer, section []byte) {
	raw := output.Bytes()
	for len(raw) > 0 {
		end := len(raw)
		if raw[end-1] == '\n' {
			end--
		}
		start := bytes.LastIndexByte(raw[:end], '\n') + 1
		if len(bytes.TrimSpace(raw[start:end])) != 0 {
			break
		}
		raw = raw[:start]
	}
	output.Truncate(len(raw))
	for {
		line, rest, found := bytes.Cut(section, []byte("\n"))
		if len(bytes.TrimSpace(line)) != 0 {
			break
		}
		if !found {
			return
		}
		section = rest
	}
	if output.Len() > 0 {
		if raw[len(raw)-1] != '\n' {
			output.WriteByte('\n')
		}
		output.WriteByte('\n')
	}
	output.Write(section)
}

// When the user wrote a whole group inline, replace only that inline value.
func editInlineTable(raw []byte, start, end int, path, remaining []string, entry any) ([]byte, error) {
	var table map[string]any
	if err := toml.Unmarshal(raw, &table); err != nil {
		return nil, err
	}
	for _, key := range path {
		var ok bool
		if table, ok = table[key].(map[string]any); !ok {
			return nil, errors.New("invalid inline configuration table")
		}
	}
	parent := table
	for _, key := range remaining[:len(remaining)-1] {
		child, ok := parent[key].(map[string]any)
		if !ok {
			if _, exists := parent[key]; exists {
				return nil, errors.New("invalid inline configuration table")
			}
			child = map[string]any{}
			parent[key] = child
		}
		parent = child
	}
	key := remaining[len(remaining)-1]
	if entry == nil {
		delete(parent, key)
	} else {
		parent[key] = entry
	}
	var encoded bytes.Buffer
	if err := toml.NewEncoder(&encoded).SetTablesInline(true).Encode(map[string]any{"value": table}); err != nil {
		return nil, err
	}
	_, value, ok := bytes.Cut(encoded.Bytes(), []byte(" = "))
	if !ok {
		return nil, errors.New("cannot encode inline configuration table")
	}
	result := append(bytes.Clone(raw[:start]), bytes.TrimSpace(value)...)
	return append(result, raw[end:]...), nil
}

func Write(path string, expected, data []byte) error {
	if len(data) > MaxSize {
		return ErrTooLarge
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".hearth-config-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	latest, err := Read(path)
	if err != nil || (latest == nil) != (expected == nil) || !bytes.Equal(latest, expected) {
		return ErrConflict
	}
	if expected == nil {
		if err = os.Link(temp.Name(), path); errors.Is(err, os.ErrExist) {
			return ErrConflict
		}
		return err
	}
	return os.Rename(temp.Name(), path)
}

// EditValue sets or, with a nil value, removes one key of a table.
// A key already in the file is replaced where it stands, keeping any comment
// after it on the line; a new key goes after the table's last key. Unlike
// EditTable it leaves the table's subtables alone, so the keys of
// [providers] can change without rewriting [providers.instances.*].
func EditValue(raw []byte, table []string, key string, value any) ([]byte, error) {
	target := append(slices.Clone(table), key)
	name := strings.Join(target, ".")
	var parser unstable.Parser
	parser.Reset(raw)
	var scope []string
	found, header := false, false
	start, end, insert := 0, 0, -1
	headerStart, headerEnd, sectionEnd := 0, 0, len(raw)
	for parser.NextExpression() {
		node := parser.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable && node.Kind != unstable.KeyValue {
			continue
		}
		var keys []string
		offset := -1
		iter := node.Key()
		for iter.Next() {
			if offset < 0 {
				offset = int(iter.Node().Raw.Offset)
			}
			keys = append(keys, string(iter.Node().Data))
		}
		if node.Kind != unstable.KeyValue {
			if header && sectionEnd == len(raw) {
				sectionEnd = bytes.LastIndexByte(raw[:offset], '\n') + 1
			}
			scope = keys
			if slices.Equal(keys, table) {
				header = true
				insert = lineEnd(raw, offset)
				headerStart, headerEnd = bytes.LastIndexByte(raw[:offset], '\n')+1, insert
			} else if len(keys) >= len(target) && slices.Equal(keys[:len(target)], target) {
				return nil, errors.New(name + " is written as a table")
			}
			continue
		}
		path := append(slices.Clone(scope), keys...)
		switch {
		case slices.Equal(path, target):
			found = true
			start = bytes.LastIndexByte(raw[:offset], '\n') + 1
			end = int(node.Raw.Offset + node.Raw.Length)
		case len(path) < len(target) && slices.Equal(path, target[:len(path)]):
			return nil, errors.New(name + " is inside an inline table")
		case len(path) > len(target) && slices.Equal(path[:len(target)], target):
			return nil, errors.New(name + " is written with dotted keys")
		case len(table) > 0 && len(scope) == 0 && len(path) > len(table) && slices.Equal(path[:len(table)], table):
			// [table] cannot follow dotted keys that already defined it.
			return nil, errors.New(strings.Join(table, ".") + " is written with dotted keys")
		}
		if slices.Equal(scope, table) {
			insert = lineEnd(raw, int(node.Raw.Offset+node.Raw.Length))
		}
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}
	var line []byte
	if value != nil {
		var encoded bytes.Buffer
		if err := toml.NewEncoder(&encoded).SetTablesInline(true).Encode(map[string]any{key: value}); err != nil {
			return nil, err
		}
		line = bytes.TrimRight(encoded.Bytes(), "\n")
	}
	var output bytes.Buffer
	switch {
	case found && value == nil:
		after := lineEnd(raw, end)
		// A table left with no keys and no comments goes with its last key.
		if header && start >= headerEnd && after <= sectionEnd && !bytes.ContainsRune(raw[headerStart:headerEnd], '#') &&
			len(bytes.TrimSpace(raw[headerEnd:start])) == 0 && len(bytes.TrimSpace(raw[after:sectionEnd])) == 0 {
			before := bytes.TrimRight(raw[:headerStart], "\n")
			rest := raw[sectionEnd:]
			output.Write(before)
			switch {
			case len(before) > 0 && len(rest) > 0:
				output.WriteString("\n\n")
			case len(before) > 0:
				output.WriteByte('\n')
			}
			output.Write(rest)
			break
		}
		output.Write(raw[:start])
		output.Write(raw[after:])
	case found:
		output.Write(raw[:start])
		output.Write(line)
		output.Write(raw[end:])
	case value == nil:
		return raw, nil
	case header || len(table) == 0:
		// Without a table the key goes after the last one that is in none.
		insert = max(insert, 0)
		output.Write(raw[:insert])
		if insert > 0 && raw[insert-1] != '\n' {
			output.WriteByte('\n')
		}
		output.Write(line)
		output.WriteByte('\n')
		output.Write(raw[insert:])
	default:
		output.Write(raw)
		appendSection(&output, []byte("["+strings.Join(table, ".")+"]\n"+string(line)+"\n"))
	}
	return output.Bytes(), nil
}

// lineEnd returns the offset just past the newline that ends offset's line.
func lineEnd(raw []byte, offset int) int {
	if newline := bytes.IndexByte(raw[offset:], '\n'); newline >= 0 {
		return offset + newline + 1
	}
	return len(raw)
}
