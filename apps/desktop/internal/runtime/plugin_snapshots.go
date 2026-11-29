package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// appendPluginJSONString preserves JSON.stringify string escaping, including
// literal HTML and Unicode line separators, for existing snapshot identities.
func appendPluginJSONString(out *strings.Builder, value string) {
	out.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 32 {
				fmt.Fprintf(out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
}

func (catalog *BundledPluginCatalog) snapshotDigest() string {
	var serialized strings.Builder
	serialized.WriteByte('{')
	for i, file := range catalog.files {
		if i > 0 {
			serialized.WriteByte(',')
		}
		appendPluginJSONString(&serialized, file.Path)
		serialized.WriteByte(':')
		appendPluginJSONString(&serialized, file.Content)
	}
	serialized.WriteByte('}')
	digest := sha256.Sum256([]byte(serialized.String()))
	return hex.EncodeToString(digest[:])
}

// pluginIconBytes matches Buffer.from(content, "base64"), which accepts URL
// alphabet and ignores non-alphabet characters up to the first padding marker.
func pluginIconBytes(content string) []byte {
	var clean strings.Builder
	for _, r := range content {
		if r == '=' {
			break
		}
		if r == '-' {
			r = '+'
		}
		if r == '_' {
			r = '/'
		}
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/' {
			clean.WriteRune(r)
		}
	}
	value := clean.String()
	if len(value)%4 == 1 {
		value = value[:len(value)-1]
	}
	decoded, _ := base64.RawStdEncoding.DecodeString(value)
	return decoded
}

// Materialize preserves content-addressed host-local resources for existing CLI
// sessions. Existing snapshots are verified, never overwritten or deleted.
// An empty base uses the original ~/.hearth/plugin-snapshots location.
func (catalog *BundledPluginCatalog) Materialize(base string) (string, error) {
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".hearth", "plugin-snapshots")
	}
	root := filepath.Join(base, catalog.snapshotDigest())
	for _, file := range catalog.files {
		target := filepath.Join(root, filepath.FromSlash(file.Path))
		content := []byte(file.Content)
		if strings.HasSuffix(file.Path, "/icon.png") {
			content = pluginIconBytes(file.Content)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return "", err
		}
		existing, err := os.ReadFile(target)
		if err == nil {
			if !bytes.Equal(existing, content) {
				return "", sshPromptError("PLUGIN_RESOURCE_CHANGED", "A bundled plugin snapshot was modified. Remove the snapshot and retry.")
			}
			continue
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		_, writeErr := output.Write(content)
		closeErr := output.Close()
		if writeErr != nil {
			return "", writeErr
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	return root, nil
}
