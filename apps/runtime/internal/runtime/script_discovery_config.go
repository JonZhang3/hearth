package runtime

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

type discoveryDocument = map[string]any

func discoveryObject(value any) discoveryDocument {
	doc, _ := value.(map[string]any)
	return doc
}

func discoveryArray(value any) []any {
	switch value := value.(type) {
	case nil:
		return nil
	case []any:
		return value
	default:
		return []any{value}
	}
}

func discoveryString(value any) string {
	text, _ := value.(string)
	return text
}

func discoveryStrings(value any) []string {
	var result []string
	for _, item := range discoveryArray(value) {
		if text, ok := item.(string); ok {
			result = append(result, text)
		}
	}
	return result
}

func discoveryAt(value any, keys ...string) any {
	for _, key := range keys {
		value = discoveryObject(value)[key]
	}
	return value
}

func discoveryKeys(value any) []string {
	return slices.Sorted(maps.Keys(discoveryObject(value)))
}

func discoveryTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case float64:
		return value != 0
	case int64:
		return value != 0
	case int:
		return value != 0
	default:
		return true
	}
}

func (d *scriptDiscovery) document(source string) discoveryDocument {
	if doc, ok := d.parsed[source]; ok {
		return doc
	}
	data, ok := d.files[source]
	if !ok || d.ctx.Err() != nil {
		return nil
	}
	var value any
	var err error
	switch {
	case strings.HasSuffix(source, ".toml"), source == "Pipfile", strings.HasSuffix(source, "/Pipfile"):
		var doc discoveryDocument
		err = toml.Unmarshal(data, &doc)
		value = doc
	case discoverySuffix(source, ".yml", ".yaml"):
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		err = decoder.Decode(&value)
		switch err {
		case nil:
			var extra yaml.Node
			if next := decoder.Decode(&extra); next != io.EOF {
				err = errors.New("expected one YAML document")
			} else {
				value = normalizeDiscoveryYAML(value)
			}
		case io.EOF:
			err = nil
		}
	case discoverySuffix(source, ".xml", ".xcscheme", ".csproj", ".fsproj", ".vbproj", ".slnx"):
		value, err = discoveryXML(data)
	default:
		if strings.HasSuffix(source, ".jsonc") {
			data = discoveryJSONC(data)
		}
		err = json.Unmarshal(data, &value)
	}
	doc := discoveryObject(value)
	if err != nil {
		d.diagnostic(source, "parse")
		doc = nil
	}
	d.parsed[source] = doc
	return doc
}

// The YAML model allows scalar keys that are strings in the discovery model.
func normalizeDiscoveryYAML(value any) any {
	switch value := value.(type) {
	case map[any]any:
		normalized := make(discoveryDocument, len(value))
		for key, item := range value {
			label, ok := discoveryYAMLKey(key)
			if ok {
				normalized[label] = normalizeDiscoveryYAML(item)
			}
		}
		return normalized
	case map[string]any:
		for key, item := range value {
			value[key] = normalizeDiscoveryYAML(item)
		}
	case []any:
		for i, item := range value {
			value[i] = normalizeDiscoveryYAML(item)
		}
	}
	return value
}

func discoveryYAMLKey(value any) (string, bool) {
	switch value := value.(type) {
	case nil:
		return "", true
	case string, bool, int, int64, uint64:
		return fmt.Sprint(value), true
	case float64:
		switch {
		case value == 0:
			return "0", true
		case math.IsInf(value, 1):
			return "Infinity", true
		case math.IsInf(value, -1):
			return "-Infinity", true
		case math.IsNaN(value):
			return "NaN", true
		default:
			key, _ := json.Marshal(value)
			return string(key), true
		}
	}
	return "", false
}

func discoverySuffix(name string, suffixes ...string) bool {
	return slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
}

// Strip JSONC comments and trailing commas without changing anything inside strings.
// Invalid comments or JSON outside these extensions still fail the JSON decoder.
func discoveryJSONC(data []byte) []byte {
	output := make([]byte, 0, len(data))
	comma := -1
	for i := 0; i < len(data); {
		switch {
		case data[i] == '/' && i+1 < len(data) && data[i+1] == '/':
			end := bytes.IndexByte(data[i+2:], '\n')
			if end < 0 {
				return output
			}
			i += end + 2
			continue
		case data[i] == '/' && i+1 < len(data) && data[i+1] == '*':
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return data
			}
			output = append(output, ' ')
			i += end + 4
			continue
		case data[i] == '"':
			comma = -1
			start := i
			i++
			for i < len(data) {
				char := data[i]
				i++
				if char == '"' {
					break
				}
				if char == '\\' && i < len(data) {
					i++
				}
			}
			output = append(output, data[start:i]...)
			continue
		case data[i] == ',':
			// A second comma is malformed even when followed by a closing bracket.
			if comma >= 0 {
				return data
			}
			comma = len(output)
		case data[i] == ']' || data[i] == '}':
			if comma >= 0 {
				if previous := bytes.TrimSpace(output[:comma]); len(previous) > 0 && (previous[len(previous)-1] == '[' || previous[len(previous)-1] == '{') {
					return data
				}
				output[comma] = ' '
			}
			comma = -1
		case data[i] != ' ' && data[i] != '\t' && data[i] != '\r' && data[i] != '\n':
			comma = -1
		}
		output = append(output, data[i])
		i++
	}
	return output
}

func discoveryXML(data []byte) (discoveryDocument, error) {
	type element struct {
		name     string
		children discoveryDocument
		text     []byte
	}
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	stack := []element{{children: make(discoveryDocument)}}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		top := &stack[len(stack)-1]
		switch token := token.(type) {
		case xml.Directive:
			return nil, errors.New("XML directives are unsupported")
		case xml.StartElement:
			if len(stack) > 128 || (len(stack) == 1 && len(top.children) != 0) {
				return nil, errors.New("invalid XML root or nesting")
			}
			item := element{name: token.Name.Local}
			if len(token.Attr) > 0 {
				item.children = make(discoveryDocument, len(token.Attr))
				for _, attribute := range token.Attr {
					item.children["@_"+attribute.Name.Local] = attribute.Value
				}
			}
			stack = append(stack, item)
		case xml.CharData:
			if len(stack) == 1 {
				if len(bytes.TrimSpace(token)) != 0 {
					return nil, errors.New("text outside XML root")
				}
			} else {
				top.text = append(top.text, token...)
			}
		case xml.EndElement:
			text := strings.TrimSpace(string(top.text))
			var value any = text
			if top.children != nil {
				if text != "" {
					top.children["#text"] = text
				}
				value = top.children
			} else if text == "true" || text == "false" {
				value = text == "true"
			}
			name := top.name
			stack = stack[:len(stack)-1]
			parent := &stack[len(stack)-1]
			if parent.children == nil {
				parent.children = make(discoveryDocument)
			}
			if existing, ok := parent.children[name]; ok {
				value = append(discoveryArray(existing), value)
			}
			parent.children[name] = value
		}
	}
	if len(stack) != 1 || len(stack[0].children) != 1 {
		return nil, errors.New("missing XML root")
	}
	return stack[0].children, nil
}
