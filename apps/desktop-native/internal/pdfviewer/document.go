// Package pdfviewer prepares an isolated PDF.js document for the native web view.
package pdfviewer

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"sync"
)

//go:generate python3 generate.py
//go:embed assets.gz
var compressed []byte

//go:embed reader.html
var template string

var assets = sync.OnceValue(func() string {
	r, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		panic(err)
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	return string(data)
})

// Document accepts bytes already authorized by the owning Runtime.
func Document(pdf []byte, errorText string) string {
	message, _ := json.Marshal(errorText)
	return strings.NewReplacer("ASSETS_JSON", assets(), "FILE_DATA", base64.StdEncoding.EncodeToString(pdf), "ERROR_TEXT", string(message)).Replace(template)
}
