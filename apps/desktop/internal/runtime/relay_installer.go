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

type relayArtifact struct {
	Platform, Arch, File, SHA256 string
	Size                         int64
	// Library names the file on the host, beside the relay that loads it. It is
	// empty for the relay itself.
	Library string
}
type relayManifest struct {
	BuildID   string
	Artifacts []relayArtifact
}
type RelayInstaller struct{ assets string }

func NewRelayInstaller(assets string) *RelayInstaller {
	if !filepath.IsAbs(assets) {
		panic("relay assets require an absolute packaged path")
	}
	return &RelayInstaller{assets: assets}
}

var (
	relayDigest  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	relayLibrary = regexp.MustCompile(`^[a-z][a-z.-]*$`)
)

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

// relayCannotRun is what a host prints when its system cannot start the relay,
// which on Linux needs glibc.
const relayCannotRun = "HEARTH_RELAY_CANNOT_RUN"

func (i *RelayInstaller) Connect(ctx context.Context, transport SSHTransport) (*RemoteRPCClient, error) {
	manifestBytes, err := os.ReadFile(filepath.Join(i.assets, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var manifest relayManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, err
	}
	if !relayDigest.MatchString(manifest.BuildID) {
		return nil, errors.New("invalid relay build manifest")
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
	// The relay goes last: a host that has it has everything beside it.
	var files []relayArtifact
	for _, artifact := range manifest.Artifacts {
		if artifact.Platform == platform && artifact.Arch == arch {
			files = append(files, artifact)
		}
	}
	slices.SortStableFunc(files, func(a, b relayArtifact) int { return strings.Compare(b.Library, a.Library) })
	if len(files) == 0 || files[len(files)-1].Library != "" {
		return nil, sshPromptError("REMOTE_PLATFORM_UNSUPPORTED", "The packaged relay does not include this host platform.")
	}
	var install func(relayArtifact) string
	attach, start := "", ""
	if platform == "win32" {
		prelude := `$root=Join-Path $HOME '.hearth/remote';$dir=Join-Path $root 'bin/` + manifest.BuildID + `';$bin=Join-Path $dir 'hearth-relay.exe';`
		install = func(artifact relayArtifact) string {
			target := `$file=$bin;`
			if artifact.Library != "" {
				target = `$file=Join-Path $dir '` + artifact.Library + `';`
			}
			return powershellCommand(prelude + target + `New-Item -ItemType Directory -Force $dir|Out-Null;$tmp=$file+'.upload';try{$out=[IO.File]::Open($tmp,[IO.FileMode]::Create);try{[Console]::OpenStandardInput().CopyTo($out)}finally{$out.Dispose()};if((Get-FileHash -Algorithm SHA256 $tmp).Hash.ToLowerInvariant() -ne '` + artifact.SHA256 + `'){throw 'Relay checksum mismatch'};Move-Item -Force $tmp $file}finally{if(Test-Path $tmp){Remove-Item $tmp}}`)
		}
		attach = powershellCommand(prelude + `if(Test-Path $bin){& $bin --attach};exit 0`)
		start = powershellCommand(prelude + `Start-Process -FilePath $bin -ArgumentList @('--data-root',$root) -WindowStyle Hidden -RedirectStandardOutput (Join-Path $root 'service.stdout.log') -RedirectStandardError (Join-Path $root 'service.log')`)
	} else {
		prelude := posixRelayPrelude(manifest.BuildID)
		install = func(artifact relayArtifact) string {
			target, check := `file="$bin"; `, `"$tmp" -h >/dev/null 2>&1 || { echo '`+relayCannotRun+`'; exit 0; }; `
			if artifact.Library != "" {
				target, check = `file="$dir/`+artifact.Library+`"; `, ""
			}
			return "/bin/sh -c " + posixQuote(prelude+target+`mkdir -p "$dir" || exit; tmp="$file.upload.$$"; trap 'rm -f "$tmp"' EXIT HUP INT TERM; cat > "$tmp" || exit; if command -v sha256sum >/dev/null 2>&1; then actual=$(sha256sum "$tmp"); elif command -v shasum >/dev/null 2>&1; then actual=$(shasum -a 256 "$tmp"); else exit 45; fi; actual=${actual%% *}; [ "$actual" = '`+artifact.SHA256+`' ] || exit 46; chmod 700 "$tmp" || exit; `+check+`mv -f "$tmp" "$file"`)
		}
		// A missing binary/service is an expected bootstrap probe, not failed SSH
		// authentication. Keep the authenticated channel credentials for deployment.
		attach = "/bin/sh -c " + posixQuote(prelude+`if [ -x "$bin" ]; then "$bin" --attach; fi; exit 0`)
		start = "/bin/sh -c " + posixQuote(prelude+posixRelayStart)
	}
	attachClient := func() (*RemoteRPCClient, error) {
		channel, err := transport.Exec(attach)
		if err != nil {
			return nil, err
		}
		client := NewRemoteRPCClient(channel, RelayRPCCodec{}, 10*time.Second)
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
		client, err := retainRelay(ctx, existing)
		if err != nil || client != nil {
			return client, err
		}
	}
	for _, artifact := range files {
		binary, err := i.read(artifact)
		if err != nil {
			return nil, err
		}
		installed, err := uploadRelayFile(ctx, transport, install(artifact), binary)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(installed)) == relayCannotRun {
			return nil, sshPromptError("REMOTE_PLATFORM_UNSUPPORTED", "The SSH host cannot run the packaged relay.")
		}
	}
	// The new binary can now probe an endpoint even when its build was absent.
	if existing, err := attachClient(); err == nil {
		client, err := retainRelay(ctx, existing)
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

// posixRelayPrelude keeps what Hearth installs on a host private to its user.
func posixRelayPrelude(build string) string {
	return `mask=$(umask); umask 077; root="$HOME/.hearth/remote"; dir="$root/bin/` + build + `"; bin="$dir/hearth-relay"; `
}

// posixRelayStart starts the service with the user's own umask, since its
// Terminals and Agents create the user's files. Its private root guards the
// service's files.
const posixRelayStart = `chmod 700 "$root" || exit; { umask "$mask"; exec nohup "$bin"; } >"$root/service.log" 2>&1 </dev/null &`

// read returns a packaged file after checking it against the manifest.
func (i *RelayInstaller) read(artifact relayArtifact) ([]byte, error) {
	if filepath.Base(artifact.File) != artifact.File || artifact.Library != "" && !relayLibrary.MatchString(artifact.Library) ||
		!relayDigest.MatchString(artifact.SHA256) || artifact.Size <= 0 || artifact.Size > 128*1024*1024 {
		return nil, errors.New("invalid relay artifact")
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
		if binary, err = io.ReadAll(io.LimitReader(reader, artifact.Size+1)); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(binary)
	if int64(len(binary)) != artifact.Size || hex.EncodeToString(sum[:]) != artifact.SHA256 {
		return nil, errors.New("relay artifact checksum mismatch")
	}
	return binary, nil
}

// relayUploadStall ends an upload that stopped moving. A slow link may take
// much longer over the whole file.
const relayUploadStall = 60 * time.Second

func uploadRelayFile(ctx context.Context, transport SSHTransport, command string, binary []byte) ([]byte, error) {
	upload, cancel := context.WithCancel(ctx)
	defer cancel()
	stalled := time.AfterFunc(relayUploadStall, cancel)
	defer stalled.Stop()
	output, err := relayCommand(upload, transport, command, progressReader{bytes.NewReader(binary), func() { stalled.Reset(relayUploadStall) }})
	if err != nil && upload.Err() != nil && ctx.Err() == nil {
		return nil, sshPromptError("REMOTE_HANDSHAKE_TIMEOUT", "Sending the relay to the SSH host stalled.")
	}
	return output, err
}

type progressReader struct {
	source io.Reader
	moved  func()
}

func (r progressReader) Read(buffer []byte) (int, error) {
	r.moved()
	return r.source.Read(buffer)
}

// retainRelay keeps busy and pre-lifecycle incarnations intact. A nil
// result means the old service acknowledged retirement and closed its channel.
func retainRelay(ctx context.Context, client *RemoteRPCClient) (*RemoteRPCClient, error) {
	hello := client.Hello()
	if client.BuildCompatible() || hello == nil || !slices.Contains(hello.Capabilities, "relay-lifecycle") {
		return client, nil
	}
	stopped, err := retireRelayIfIdle(ctx, client)
	if err != nil {
		client.Close()
		return nil, err
	}
	if stopped {
		return nil, nil
	}
	return client, nil
}

func retireRelayIfIdle(ctx context.Context, client *RemoteRPCClient) (bool, error) {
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
