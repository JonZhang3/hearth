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

// lastRemoteLines returns the last lines a remote command printed. The host's
// shell may print its own text first, such as a greeting in .bashrc.
func lastRemoteLines(output []byte, count int) []string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(output), "\r\n", "\n")), "\n")
	return lines[max(0, len(lines)-count):]
}

// A host that cannot take the relay prints one of these and the reason.
const (
	relayCannotWrite = "HEARTH_RELAY_CANNOT_WRITE:"
	relayCannotRun   = "HEARTH_RELAY_CANNOT_RUN:"
)

// relayInstallFailure names what the person can repair on the host.
func relayInstallFailure(output []byte) error {
	line := lastRemoteLines(output, 1)[0]
	reason, writing := strings.CutPrefix(line, relayCannotWrite)
	if !writing {
		var running bool
		if reason, running = strings.CutPrefix(line, relayCannotRun); !running {
			return nil
		}
	}
	switch {
	case diskFull(reason):
		return sshPromptError("REMOTE_DISK_FULL", "The SSH host's disk is full: "+reason)
	case writing:
		return sshPromptError("REMOTE_HOME_UNWRITABLE", "The SSH host cannot store the relay: "+reason)
	case strings.Contains(reason, "ermission denied"):
		return sshPromptError("REMOTE_HOME_NOEXEC", "The SSH host does not run programs from the home directory: "+reason)
	}
	return sshPromptError("REMOTE_PLATFORM_UNSUPPORTED", "The SSH host cannot run Hearth: "+reason)
}

func diskFull(reason string) bool {
	for _, known := range []string{"No space left on device", "no space left on device", "quota exceeded", "database or disk is full"} {
		if strings.Contains(reason, known) {
			return true
		}
	}
	return false
}

// relayStreamStart precedes the relay's frames, which the host's shell may put
// its own text before.
const relayStreamStart = "HEARTH_RELAY_STREAM:"

// relayStream reads what follows relayStreamStart.
type relayStream struct {
	SSHChannel
	started bool
	pending []byte
}

// begin waits for relayStreamStart.
func (s *relayStream) begin() error {
	for !s.started {
		buffer := make([]byte, 4096)
		n, err := s.SSHChannel.Read(buffer)
		s.pending = append(s.pending, buffer[:n]...)
		if _, rest, found := bytes.Cut(s.pending, []byte(relayStreamStart)); found {
			s.started, s.pending = true, rest
		} else if err != nil {
			return err
		} else if len(s.pending) > 1024*1024 {
			return errors.New("The SSH host's shell printed too much before the relay started.")
		}
	}
	return nil
}

func (s *relayStream) Read(p []byte) (int, error) {
	if err := s.begin(); err != nil {
		return 0, err
	}
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		return n, nil
	}
	return s.SSHChannel.Read(p)
}

// posixRelayPlatform reads what `uname -sm` printed.
func posixRelayPlatform(line string) (platform, arch string, known bool) {
	fields := strings.Fields(line)
	if len(fields) != 2 {
		return "", "", false
	}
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
	return platform, arch, platform != "" && arch != ""
}

// relayPlatform reports the host's system in the manifest's terms.
func relayPlatform(ctx context.Context, transport SSHTransport) (platform, arch string, err error) {
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	output, probeErr := relayCommand(probe, transport, "uname -sm", nil)
	cancel()
	if probeErr == nil {
		if platform, arch, known := posixRelayPlatform(lastRemoteLines(output, 1)[0]); known {
			return platform, arch, nil
		}
	}
	probe, cancel = context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	output, err = relayCommand(probe, transport, powershellCommand(`[pscustomobject]@{platform='win32';arch=[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()}|ConvertTo-Json -Compress`), nil)
	if err != nil {
		return "", "", sshPromptError("REMOTE_PLATFORM_UNSUPPORTED", "The SSH host platform could not be detected.")
	}
	var detected struct{ Platform, Arch string }
	if json.Unmarshal([]byte(lastRemoteLines(output, 1)[0]), &detected) != nil {
		return "", "", errors.New("invalid host platform response")
	}
	return detected.Platform, detected.Arch, nil
}

// relayPackage is this build's relay for one kind of host, and the commands that
// manage it there.
type relayPackage struct {
	buildID, platform string
	files             []relayArtifact // The relay goes last: a host that has it has everything beside it.
}

func (i *RelayInstaller) packageFor(platform, arch string) (*relayPackage, error) {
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
	return &relayPackage{buildID: manifest.BuildID, platform: platform, files: files}, nil
}

func (p *relayPackage) command(posix, windows string) string {
	if p.platform == "win32" {
		return powershellCommand(windowsRelayPrelude(p.buildID) + windows)
	}
	return "/bin/sh -c " + posixQuote(posixRelayPrelude(p.buildID)+posix)
}

// install stores the file it reads from its input.
func (p *relayPackage) install(artifact relayArtifact) string {
	posixFile, windowsFile, check := `file="$bin"; `, `$file=$bin;`, `reason=$("$tmp" -h 2>&1) || refuse '`+relayCannotRun+`'; `
	if artifact.Library != "" {
		posixFile, windowsFile, check = `file="$dir/`+artifact.Library+`"; `, `$file=Join-Path $dir '`+artifact.Library+`';`, ""
	}
	return p.command(
		posixFile+`refuse() { printf '%s' "$1"; printf '%s\n' "$reason" | tr '\n' ' '; exit 0; }; reason=$(mkdir -p "$dir" 2>&1) || refuse '`+relayCannotWrite+`'; tmp="$file.upload.$$"; trap 'rm -f "$tmp"' EXIT HUP INT TERM; reason=$( { cat > "$tmp"; } 2>&1) || refuse '`+relayCannotWrite+`'; if command -v sha256sum >/dev/null 2>&1; then actual=$(sha256sum "$tmp"); elif command -v shasum >/dev/null 2>&1; then actual=$(shasum -a 256 "$tmp"); else exit 45; fi; actual=${actual%% *}; [ "$actual" = '`+artifact.SHA256+`' ] || exit 46; chmod 700 "$tmp" || exit; `+check+`mv -f "$tmp" "$file"`,
		windowsFile+`New-Item -ItemType Directory -Force $dir|Out-Null;$tmp=$file+'.upload';try{$out=[IO.File]::Open($tmp,[IO.FileMode]::Create);try{[Console]::OpenStandardInput().CopyTo($out)}finally{$out.Dispose()};if((Get-FileHash -Algorithm SHA256 $tmp).Hash.ToLowerInvariant() -ne '`+artifact.SHA256+`'){throw 'Relay checksum mismatch'};Move-Item -Force $tmp $file}finally{if(Test-Path $tmp){Remove-Item $tmp}}`)
}

// installed lists the digests of the package's files that the host has in place.
// An upload that never finished leaves its own file beside them.
func (p *relayPackage) installed() string {
	posix, windows := `"$bin"`, `$bin`
	for _, artifact := range p.files {
		if artifact.Library != "" {
			posix += ` "$dir/` + artifact.Library + `"`
			windows += `,(Join-Path $dir '` + artifact.Library + `')`
		}
	}
	return p.command(
		`for f in `+posix+`; do if command -v sha256sum >/dev/null 2>&1; then sha256sum "$f"; else shasum -a 256 "$f"; fi; done 2>/dev/null; exit 0`,
		`foreach($f in @(`+windows+`)){if(Test-Path $f){(Get-FileHash -Algorithm SHA256 $f).Hash.ToLowerInvariant()}}`)
}

// attach connects to the running service. A missing binary or service is an
// expected bootstrap probe, not a failed command.
func (p *relayPackage) attach(forwardsAgent bool) string {
	options := " attach"
	if forwardsAgent && p.platform != "win32" {
		options += " --forward-agent"
	}
	return p.command(
		`printf '`+relayStreamStart+`'; if [ -x "$bin" ]; then "$bin"`+options+`; fi; exit 0`,
		`[Console]::Out.Write('`+relayStreamStart+`');[Console]::Out.Flush();if(Test-Path $bin){& $bin`+options+`};exit 0`)
}

// start leaves the service without the session's own SSH agent, which ends with
// the session. An attachment offers the one to use.
func (p *relayPackage) start(forwardsAgent bool) string {
	posix := posixRelayStart
	if forwardsAgent {
		posix = "unset SSH_AUTH_SOCK; " + posix
	}
	return p.command(posix, `$logs=Join-Path $root 'logs';New-Item -ItemType Directory -Force $logs|Out-Null;Start-Process -FilePath $bin -ArgumentList @('serve','--ssh') -WindowStyle Hidden -RedirectStandardOutput (Join-Path $logs 'runtime.stdout.log') -RedirectStandardError (Join-Path $logs 'runtime.log')`)
}

// channels serves every later channel of a connection from one command.
func (p *relayPackage) channels() string {
	return p.command(
		`umask "$mask"; printf '`+relayStreamStart+`'; exec "$bin" `+RemoteChannelsMode,
		`[Console]::Out.Write('`+relayStreamStart+`');[Console]::Out.Flush();& $bin `+RemoteChannelsMode+`;exit $LASTEXITCODE`)
}

// relayRunner runs one command on a host and returns what it printed.
type relayRunner func(ctx context.Context, command string, input []byte) ([]byte, error)

// deploy puts the files of the package on the host that are not there yet.
func (i *RelayInstaller) deploy(ctx context.Context, relay *relayPackage, run relayRunner) error {
	present, err := run(ctx, relay.installed(), nil)
	if err != nil {
		return err
	}
	for _, artifact := range relay.files {
		if strings.Contains(string(present), artifact.SHA256) {
			continue
		}
		binary, err := i.read(artifact)
		if err != nil {
			return err
		}
		output, err := run(ctx, relay.install(artifact), binary)
		// A host that refuses the file stops reading it, so the upload fails too.
		if refused := relayInstallFailure(output); refused != nil {
			return refused
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// agentForwarder is a transport that may offer this computer's SSH agent.
type agentForwarder interface{ ForwardsAgent() bool }

func (i *RelayInstaller) Connect(ctx context.Context, transport SSHTransport) (*RemoteRPCClient, error) {
	if computer, ok := transport.(*computerTransport); ok {
		return computer.attach(ctx) // It has a Runtime of its own.
	}
	platform, arch, err := relayPlatform(ctx, transport)
	if err != nil {
		return nil, err
	}
	relay, err := i.packageFor(platform, arch)
	if err != nil {
		return nil, err
	}
	forwarder, ok := transport.(agentForwarder)
	forwardsAgent := ok && forwarder.ForwardsAgent()
	attach := relay.attach(forwardsAgent)
	attachClient := func() (*RemoteRPCClient, error) {
		channel, err := transport.Exec(attach)
		if err != nil {
			return nil, err
		}
		client := NewRemoteRPCClient(&relayStream{SSHChannel: channel}, RelayRPCCodec{}, 10*time.Second)
		ready, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		hello, err := client.Ready(ready)
		if err != nil {
			client.Close()
			return nil, err
		}
		client.installed = relay.buildID
		client.SetBuildCompatible(hello.BuildID == relay.buildID || slices.Contains(hello.Capabilities, RemoteStandaloneCapability))
		return client, nil
	}
	if existing, err := attachClient(); err == nil {
		client, err := retainRelay(ctx, existing)
		if err != nil || client != nil {
			return client, err
		}
	}
	if err := i.deploy(ctx, relay, func(ctx context.Context, command string, input []byte) ([]byte, error) {
		return uploadRelayFile(ctx, transport, command, input)
	}); err != nil {
		return nil, err
	}
	// The new binary can now probe an endpoint even when its build was absent.
	if existing, err := attachClient(); err == nil {
		client, err := retainRelay(ctx, existing)
		if err != nil || client != nil {
			return client, err
		}
	}
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err = relayCommand(startup, transport, relay.start(forwardsAgent), nil)
	cancel()
	if err != nil {
		return nil, err
	}
	// The service first waits for one that is stopping and for the login shell.
	deadline := time.Now().Add(30 * time.Second)
	control := relayControl{transport, platform}
	watched := time.Now()
	for {
		if client, err := attachClient(); err == nil {
			return client, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ended := false
		if time.Since(watched) > time.Second {
			running, err := control.running(ctx)
			ended, watched = err == nil && !running, time.Now()
		}
		if ended || time.Now().After(deadline) {
			output, _ := control.log(ctx)
			return nil, relayStartFailure(output)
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

// relayStartFailure says why a service that was started never answered.
func relayStartFailure(reason string) error {
	switch {
	case strings.Contains(reason, ErrStorageVersion.Error()):
		return sshPromptError("REMOTE_SERVICE_NEWER", "A newer Hearth has updated the data on the SSH host: "+reason)
	case diskFull(reason):
		return sshPromptError("REMOTE_DISK_FULL", "The SSH host's disk is full: "+reason)
	}
	return sshPromptError("REMOTE_SERVICE_START_FAILED", "The SSH service did not start: "+reason)
}

// posixRelayPrelude keeps what Hearth installs on a host private to its user.
func posixRelayPrelude(build string) string {
	return `mask=$(umask); umask 077; root="$HOME/.hearth"; dir="$root/bin/` + build + `"; bin="$dir/hearth-runtime"; `
}

func windowsRelayPrelude(build string) string {
	return `$root=Join-Path $HOME '.hearth';$dir=Join-Path $root 'bin/` + build + `';$bin=Join-Path $dir 'hearth-runtime.exe';`
}

// posixRelayStart starts the service with the user's own umask, since its
// Terminals and Agents create the user's files. Its private root guards the
// service's files.
const posixRelayStart = `chmod 700 "$root" && mkdir -p "$root/logs" && : >"$root/logs/runtime.log" || exit; { umask "$mask"; exec nohup "$bin" serve --ssh; } >>"$root/logs/runtime.log" 2>&1 </dev/null &`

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

// retainRelay keeps busy, newer and pre-lifecycle incarnations intact. A nil
// result means the old service acknowledged retirement and closed its channel.
func retainRelay(ctx context.Context, client *RemoteRPCClient) (*RemoteRPCClient, error) {
	hello := client.Hello()
	if hello != nil && hello.DataVersion > sqliteCurrentVersion() {
		// This build cannot open the data, so retiring that service would only
		// leave the host without one.
		client.Close()
		return nil, sshPromptError("REMOTE_SERVICE_NEWER", "A newer Hearth serves this SSH host.")
	}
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
	// Its owner has let go of the client by then, so the next request attaches
	// to a new service.
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-closed:
		return true, nil
	case <-wait.Done():
		client.Close()
		return false, wait.Err()
	}
}
