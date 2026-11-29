package runtime

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

type nativeRelayArtifact struct {
	Platform, Arch, File, SHA256 string
	Size                         int64
}
type nativeRelayManifest struct {
	BuildID   string
	Artifacts []nativeRelayArtifact
}
type NativeRelayInstaller struct{ assets string }

func NewNativeRelayInstaller(assets string) *NativeRelayInstaller {
	if !filepath.IsAbs(assets) {
		panic("relay assets require an absolute packaged path")
	}
	return &NativeRelayInstaller{assets: assets}
}

var relayDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func posixQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
func powershellCommand(script string) string {
	units := utf16.Encode([]rune("$ErrorActionPreference='Stop';" + script))
	raw := make([]byte, 2*len(units))
	for i, value := range units {
		raw[2*i] = byte(value)
		raw[2*i+1] = byte(value >> 8)
	}
	return "powershell.exe -NoProfile -NonInteractive -EncodedCommand " + base64.StdEncoding.EncodeToString(raw)
}
func relayCommand(ctx context.Context, transport SSHTransport, command string, input io.Reader) ([]byte, error) {
	channel, err := transport.Exec(command)
	if err != nil {
		return nil, err
	}
	defer func() { _ = channel.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
	defer stop()
	writeDone := make(chan error, 1)
	go func() {
		var err error
		if input != nil {
			_, err = io.Copy(channel, input)
		}
		closeErr := channel.CloseWrite()
		writeDone <- errors.Join(err, closeErr)
	}()
	output, err := io.ReadAll(io.LimitReader(channel, 1024*1024+1))
	if err != nil || len(output) > 1024*1024 {
		_ = channel.Close()
		if err == nil {
			err = errors.New("remote command output exceeded its limit")
		}
	}
	writeErr := <-writeDone
	waitErr := channel.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return output, errors.Join(err, writeErr, waitErr)
}
func (i *NativeRelayInstaller) Connect(ctx context.Context, transport SSHTransport) (*RemoteRPCClient, error) {
	manifestBytes, err := os.ReadFile(filepath.Join(i.assets, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var manifest nativeRelayManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, err
	}
	if !relayDigest.MatchString(manifest.BuildID) {
		return nil, errors.New("invalid native relay build manifest")
	}
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	output, probeErr := relayCommand(probe, transport, "uname -sm", nil)
	cancel()
	platform, arch := "", ""
	if probeErr == nil {
		fields := strings.Fields(strings.TrimSpace(string(output)))
		if len(fields) == 2 {
			switch strings.ToLower(fields[0]) {
			case "darwin":
				platform = "darwin"
			case "linux":
				platform = "linux"
			}
			switch strings.ToLower(fields[1]) {
			case "aarch64", "arm64":
				arch = "arm64"
			case "x86_64", "amd64":
				arch = "x64"
			}
		}
	}
	if platform == "" || arch == "" {
		probe, cancel := context.WithTimeout(ctx, 15*time.Second)
		output, err = relayCommand(probe, transport, powershellCommand(`[pscustomobject]@{platform='win32';arch=[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()}|ConvertTo-Json -Compress`), nil)
		cancel()
		if err != nil {
			return nil, sshPromptError("REMOTE_PLATFORM_UNSUPPORTED", "The SSH host platform could not be detected.")
		}
		var detected struct{ Platform, Arch string }
		if json.Unmarshal(output, &detected) != nil {
			return nil, errors.New("invalid host platform response")
		}
		platform, arch = detected.Platform, detected.Arch
	}
	var artifact *nativeRelayArtifact
	for index := range manifest.Artifacts {
		candidate := &manifest.Artifacts[index]
		if candidate.Platform == platform && candidate.Arch == arch {
			artifact = candidate
			break
		}
	}
	if artifact == nil {
		return nil, sshPromptError("REMOTE_PLATFORM_UNSUPPORTED", "The packaged native relay does not include this host platform.")
	}
	if filepath.Base(artifact.File) != artifact.File || !relayDigest.MatchString(artifact.SHA256) || artifact.Size <= 0 || artifact.Size > 128*1024*1024 {
		return nil, errors.New("invalid native relay artifact")
	}
	binary, err := os.ReadFile(filepath.Join(i.assets, artifact.File))
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(artifact.File, ".gz") {
		reader, err := gzip.NewReader(bytes.NewReader(binary))
		if err != nil {
			return nil, err
		}
		defer func() { _ = reader.Close() }()
		binary, err = io.ReadAll(io.LimitReader(reader, artifact.Size+1))
		if err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(binary)
	if int64(len(binary)) != artifact.Size || hex.EncodeToString(sum[:]) != artifact.SHA256 {
		return nil, errors.New("native relay artifact checksum mismatch")
	}
	install, attach, start := "", "", ""
	if platform == "win32" {
		prelude := `$root=Join-Path $HOME '.hearth/remote/native';$dir=Join-Path $root 'bin/` + manifest.BuildID + `';$bin=Join-Path $dir 'hearth-relay.exe';`
		install = powershellCommand(prelude + `New-Item -ItemType Directory -Force $dir|Out-Null;$tmp=$bin+'.upload';try{$file=[IO.File]::Open($tmp,[IO.FileMode]::Create);try{[Console]::OpenStandardInput().CopyTo($file)}finally{$file.Dispose()};if((Get-FileHash -Algorithm SHA256 $tmp).Hash.ToLowerInvariant() -ne '` + artifact.SHA256 + `'){throw 'Native relay checksum mismatch'};Move-Item -Force $tmp $bin}finally{if(Test-Path $tmp){Remove-Item $tmp}}`)
		attach = powershellCommand(prelude + `if(Test-Path $bin){& $bin --attach};exit 0`)
		start = powershellCommand(prelude + `Start-Process -FilePath $bin -ArgumentList @('--data-root',$root) -WindowStyle Hidden -RedirectStandardOutput (Join-Path $root 'service.stdout.log') -RedirectStandardError (Join-Path $root 'service.log')`)
	} else {
		prelude := `umask 077; root="$HOME/.hearth/remote/native"; dir="$root/bin/` + manifest.BuildID + `"; bin="$dir/hearth-relay"; `
		install = "/bin/sh -c " + posixQuote(prelude+`mkdir -p "$dir" || exit; tmp="$bin.upload.$$"; trap 'rm -f "$tmp"' EXIT HUP INT TERM; cat > "$tmp" || exit; if command -v sha256sum >/dev/null 2>&1; then actual=$(sha256sum "$tmp"); elif command -v shasum >/dev/null 2>&1; then actual=$(shasum -a 256 "$tmp"); else exit 45; fi; actual=${actual%% *}; [ "$actual" = '`+artifact.SHA256+`' ] || exit 46; chmod 700 "$tmp" && mv -f "$tmp" "$bin"`)
		// A missing binary/service is an expected bootstrap probe, not failed SSH
		// authentication. Keep the authenticated channel credentials for deployment.
		attach = "/bin/sh -c " + posixQuote(prelude+`if [ -x "$bin" ]; then "$bin" --attach; fi; exit 0`)
		start = "/bin/sh -c " + posixQuote(prelude+`nohup "$bin" >"$root/service.log" 2>&1 </dev/null &`)
	}
	attachClient := func() (*RemoteRPCClient, error) {
		channel, err := transport.Exec(attach)
		if err != nil {
			return nil, err
		}
		client := NewRemoteRPCClient(channel, NativeRemoteRPCCodec{}, 10*time.Second)
		ready, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		hello, err := client.Ready(ready)
		if err != nil {
			client.Close()
			return nil, err
		}
		client.SetBuildCompatible(hello.BuildID == manifest.BuildID)
		return client, nil
	}
	if existing, err := attachClient(); err == nil {
		client, err := retainNativeRelay(ctx, existing)
		if err != nil || client != nil {
			return client, err
		}
	}
	upload, cancel := context.WithTimeout(ctx, 120*time.Second)
	_, err = relayCommand(upload, transport, install, bytes.NewReader(binary))
	cancel()
	if err != nil {
		return nil, err
	}
	// The new binary can now probe an endpoint even when its build was absent.
	if existing, err := attachClient(); err == nil {
		client, err := retainNativeRelay(ctx, existing)
		if err != nil || client != nil {
			return client, err
		}
	}
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err = relayCommand(startup, transport, start, nil)
	cancel()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if client, err := attachClient(); err == nil {
			return client, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, sshPromptError("REMOTE_SERVICE_UNRESPONSIVE", "The native SSH service did not start.")
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// retainNativeRelay keeps busy and pre-lifecycle incarnations intact. A nil
// result means the old service acknowledged retirement and closed its channel.
func retainNativeRelay(ctx context.Context, client *RemoteRPCClient) (*RemoteRPCClient, error) {
	hello := client.Hello()
	if client.BuildCompatible() || hello == nil || !slices.Contains(hello.Capabilities, "relay-lifecycle") {
		return client, nil
	}
	stopped, err := retireNativeRelayIfIdle(ctx, client)
	if err != nil {
		client.Close()
		return nil, err
	}
	if stopped {
		return nil, nil
	}
	return client, nil
}

func retireNativeRelayIfIdle(ctx context.Context, client *RemoteRPCClient) (bool, error) {
	closed := make(chan struct{})
	detach := client.OnClose(func() { close(closed) })
	defer detach()
	timeout := 30 * time.Second
	result, err := client.Request(ctx, "sshRelay.stopIfIdle", json.RawMessage(`{}`), RemoteRPCOptions{Timeout: &timeout})
	if err != nil {
		return false, err
	}
	status, ok := result.(*c.RemoteRelayStopResult)
	if !ok {
		return false, errors.New("invalid relay retirement response")
	}
	if !status.Stopped {
		return false, nil
	}
	if !client.IsClosed() {
		wait, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		select {
		case <-closed:
		case <-wait.Done():
			client.Close()
			return false, wait.Err()
		}
	}
	return true, nil
}
