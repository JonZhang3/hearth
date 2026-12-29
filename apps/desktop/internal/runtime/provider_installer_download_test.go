package runtime

import (
	"bytes"
	"compress/gzip"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// No partial, oversized, failed or stalled download may become executable script
// bytes. A compressed response must be limited after decoding as well as by header.
func TestInstallerDownloadRejectsIncompleteAndOversizedPayloads(t *testing.T) {
	t.Parallel()
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write(bytes.Repeat([]byte("x"), providerInstallerDownloadLimit+1))
	_ = writer.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/declared":
			w.Header().Set("Content-Length", strconv.Itoa(providerInstallerDownloadLimit+1))
			w.WriteHeader(200)
		case "/streamed":
			_, _ = w.Write(bytes.Repeat([]byte("x"), providerInstallerDownloadLimit+1))
		case "/compressed":
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(compressed.Len()))
			_, _ = w.Write(compressed.Bytes())
		case "/failure":
			http.Error(w, "not a script", http.StatusServiceUnavailable)
		case "/truncated":
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("partial"))
		case "/stalled":
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer server.Close()
	for _, path := range []string{"/declared", "/streamed", "/compressed", "/failure", "/truncated", "/stalled"} {
		timeout := time.Second
		if path == "/stalled" {
			timeout = 50 * time.Millisecond
		}
		body, err := downloadProviderInstaller(server.Client(), server.URL+path, timeout)
		if err == nil || body != nil {
			t.Fatal("unsafe download returned executable payload", path, len(body), err)
		}
	}
}

// A complete redirect/gzip response must preserve its bytes. Fetch's null-body
// responses are distinct from an ordinary 200 response containing an empty script.
func TestInstallerDownloadPreservesCompleteResponseSemantics(t *testing.T) {
	t.Parallel()
	payload := []byte("#!/bin/sh\nprintf 'fixture only'\n")
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write(payload)
	_ = writer.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/gzip", http.StatusFound)
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(compressed.Bytes())
		case "/empty":
			w.WriteHeader(200)
		case "/null":
			w.WriteHeader(204)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	defer server.Close()
	body, err := DownloadProviderInstaller(server.Client(), server.URL+"/redirect")
	if err != nil || !bytes.Equal(body, payload) {
		t.Fatal("complete script changed", string(body), err)
	}
	body, err = DownloadProviderInstaller(server.Client(), server.URL+"/empty")
	if err != nil || len(body) != 0 {
		t.Fatal("ordinary empty response changed", body, err)
	}
	body, err = DownloadProviderInstaller(server.Client(), server.URL+"/null")
	if err == nil || body != nil {
		t.Fatal("null response became executable", body, err)
	}
	body, err = DownloadProviderInstaller(server.Client(), server.URL+"/loop")
	if err == nil || body != nil {
		t.Fatal("redirect loop accepted", body, err)
	}
}

// Failed downloads cannot start even a correctly resolved interpreter. Complete
// downloads run in the shell that installs on this platform, with their arguments.
func TestInstallerStartsOnlyAfterCompleteDownload(t *testing.T) {
	t.Parallel()
	shell, found := providers.InstallerShell(t.TempDir(), os.Environ())
	if !found {
		t.Skip("Git for Windows is not installed")
	}
	payload := []byte("printf 'installed %s' \"$1\"\nprintf 'warning' >&2\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "failed download", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	url := server.URL + "/good"
	command := ProviderMaintenanceCommand{Command: shell, Args: []string{"-s", "--", "2.6.0"}, ScriptURL: &url}
	output, err := runProviderInstaller(server.Client(), command, *config)
	if err != nil || output.Stdout != "installed 2.6.0" || output.Stderr != "warning" {
		t.Fatal("complete installer input changed", output, err)
	}
	url = server.URL + "/bad"
	marker := filepath.Join(t.TempDir(), "unexpected-interpreter")
	command.Args = []string{"-c", `printf touched > "$1"`, "fixture", marker}
	if _, err = runProviderInstaller(server.Client(), command, *config); err == nil {
		t.Fatal("failed download reported successful execution")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("interpreter started before download validation", err)
	}
}

// A PowerShell installer must run as a whole, and one that failed must never
// count as an installation: scripts only end with an exit code when run as a file.
func TestPowerShellInstallerReportsItsFailure(t *testing.T) {
	t.Parallel()
	command := providerInstallScriptCommand("grok", "windows")
	if _, err := exec.LookPath(command.Command); err != nil {
		t.Skip("PowerShell is not installed")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("param([string]$Version = '')\n\nfunction Get-Text {\n\n    'installed'\n}\n\nGet-Text\n"))
		if r.URL.Path == "/failing.ps1" {
			_, _ = w.Write([]byte("[Console]::Error.WriteLine('no build')\nif ($PSCommandPath) { exit 1 }\n"))
		}
	}))
	defer server.Close()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"grok","displayName":"P","enabled":true,"binaryPath":"grok"}`))
	if err != nil {
		t.Fatal(err)
	}
	url := server.URL + "/install.ps1"
	command.ScriptURL = &url
	output, err := runProviderInstaller(server.Client(), command, *config)
	if err != nil || strings.TrimSpace(output.Stdout) != "installed" {
		t.Fatal("complete script did not run", output, err)
	}
	url = server.URL + "/failing.ps1"
	output, err = runProviderInstaller(server.Client(), command, *config)
	if err == nil || strings.TrimSpace(output.Stderr) != "no build" {
		t.Fatal("failed installer counted as done", output, err)
	}
}
