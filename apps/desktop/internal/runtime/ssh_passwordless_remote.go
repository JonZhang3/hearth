package runtime

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

//go:embed sshkeys/authorized_keys.sh
var sshUnixKeys string

//go:embed sshkeys/authorized_keys.ps1
var sshWindowsKeys string

func authorizationCommand(platform, action string) string {
	if platform == "windows" {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = w.Write([]byte("$action='" + action + "'\n" + sshWindowsKeys))
		_ = w.Close()
		return powershellCommand("$m=[IO.MemoryStream]::new([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(b.Bytes()) + "')); $g=[IO.Compression.GZipStream]::new($m,[IO.Compression.CompressionMode]::Decompress); & ([scriptblock]::Create(([IO.StreamReader]::new($g)).ReadToEnd()))")
	}
	// Keep a single command line even for accounts using a non-POSIX login shell.
	var encoded strings.Builder
	for _, b := range []byte("action=" + action + "\n" + sshUnixKeys) {
		fmt.Fprintf(&encoded, "\\0%03o", b)
	}
	return "/bin/sh -c " + posixQuote(`exec /bin/sh -c "$(printf '%b' '`+encoded.String()+`')"`)
}

// Derive the public key from the private identity on every attempt. A stale or
// replaced .pub file must never authorize an unrelated key on the remote host.
func prepareManagedKey(ctx context.Context, dir string, r *sshKeyRecord) error {
	identity := filepath.Join(dir, "identity")
	keygen := "ssh-keygen"
	if runtime.GOOS == "windows" {
		keygen += ".exe"
	}
	ssh := FindSystemSSH()
	if ssh == "" {
		return sshPromptError("SSH_CLIENT_UNAVAILABLE", "OpenSSH is unavailable.")
	}
	keygen = filepath.Join(filepath.Dir(ssh), keygen)
	if runtime.GOOS == "windows" {
		const protect = `$ErrorActionPreference='Stop'; $p=$env:HEARTH_KEY_DIRECTORY; $owner=[Security.Principal.WindowsIdentity]::GetCurrent().User; $acl=[Security.AccessControl.DirectorySecurity]::new(); $acl.SetAccessRuleProtection($true,$false); $acl.SetOwner($owner); foreach($sid in @($owner,[Security.Principal.SecurityIdentifier]::new('S-1-5-18'))) { $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($sid,'FullControl','ContainerInherit,ObjectInherit','None','Allow')) }; Set-Acl -LiteralPath $p -AclObject $acl; Get-ChildItem -LiteralPath $p -File | ForEach-Object { $a=[Security.AccessControl.FileSecurity]::new(); $a.SetAccessRuleProtection($false,$false); Set-Acl -LiteralPath $_.FullName -AclObject $a }`
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", protect)
		configureSSHCommand(cmd)
		cmd.Env = append(os.Environ(), "HEARTH_KEY_DIRECTORY="+dir)
		if err := cmd.Run(); err != nil {
			return err
		}
	} else {
		if err := os.Chmod(dir, 0700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(identity)
	if errors.Is(err, os.ErrNotExist) {
		if r.PublicKey != "" {
			return sshPromptError("SSH_PASSWORDLESS_KEY_MISSING", "Revoke the original key before replacing it.")
		}
		cmd := exec.CommandContext(ctx, keygen, "-q", "-t", "ed25519", "-N", "", "-C", "hearth-ssh:"+r.ID, "-f", identity)
		configureSSHCommand(cmd)
		if err := cmd.Run(); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("invalid managed SSH identity")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(identity, 0600); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, keygen, "-y", "-P", "", "-f", identity)
	configureSSHCommand(cmd)
	pub, err := cmd.Output()
	if err != nil {
		return err
	}
	parts := strings.Fields(string(pub))
	if len(parts) < 2 || parts[0] != "ssh-ed25519" {
		return errors.New("invalid managed SSH identity")
	}
	raw, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return err
	}
	key := parts[0] + " " + parts[1] + " hearth-ssh:" + r.ID
	if r.PublicKey != "" && key != r.PublicKey {
		return errors.New("managed SSH identity changed")
	}
	r.PublicKey = key
	digest := sha256.Sum256(raw)
	fingerprint := "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:])
	r.Fingerprint = &fingerprint
	return nil
}
func (m *SSHPasswordless) runKey(ctx context.Context, r *sshKeyRecord, action string) error {
	phase := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.Phase = &name
		return m.save(*r)
	}
	dir := filepath.Join(m.root, r.ID)
	identity := filepath.Join(dir, "identity")
	if action == "configure" {
		if err := phase("key"); err != nil {
			return err
		}
		if err := prepareManagedKey(ctx, dir, r); err != nil {
			return err
		}
	} else if !r.RemoteMayContainKey {
		return nil
	}
	if err := phase("authentication"); err != nil {
		return err
	}
	scope, err := m.connections.AuthenticationScope(r.ConnectionProfileID)
	if err != nil {
		return err
	}
	defer scope.Close()
	ask := func(child context.Context, q SSHQuestion) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		result, err := scope.Ask(q)
		if err != nil {
			return "", err
		}
		select {
		case a := <-result:
			return a.Value, a.Err
		case <-ctx.Done():
			return "", ctx.Err()
		case <-child.Done():
			return "", child.Err()
		}
	}
	target := SSHExecutionTarget{Target: r.Target}
	pinned := []string{"-o", "Hostname=" + r.Host, "-p", strconv.Itoa(r.Port), "-l", r.Username, "-o", "AddKeysToAgent=no", "-o", "ClearAllForwardings=yes", "-o", "RemoteCommand=none", "-o", "StdinNull=no", "-o", "ForkAfterAuthentication=no", "-o", "SessionType=default", "-o", "ForwardAgent=no"}
	if _, err := os.Stat(identity); err == nil {
		pinned = append(pinned, "-i", identity)
	}
	args := append(pinned, BuildSystemSSHArgs(target)[1:]...)
	tr, err := NewOpenSSHTransport(target, r.Config, m.connections.trustPath, m.helper, ask, args)
	if err != nil {
		return err
	}
	defer tr.Close()
	probe := func(t SSHTransport) error {
		token := "hearth-" + uuid.NewString()
		out, err := relayCommand(ctx, t, "echo "+token, nil)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(out)) != token {
			return errors.New("SSH authentication probe failed")
		}
		return nil
	}
	if err = probe(tr); err != nil {
		return err
	}
	if r.Platform == "" {
		out, err := relayCommand(ctx, tr, "uname -s", nil)
		platform := ""
		if err == nil {
			platform = strings.TrimSpace(string(out))
		}
		switch platform {
		case "Darwin", "Linux", "FreeBSD", "NetBSD", "OpenBSD":
			r.Platform = "unix"
		default:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			out, err = relayCommand(ctx, tr, powershellCommand("[Console]::WriteLine('HEARTH_WINDOWS')"), nil)
			if err != nil || strings.TrimSpace(string(out)) != "HEARTH_WINDOWS" {
				return errors.New("unsupported SSH host operating system")
			}
			r.Platform = "windows"
		}
	}
	remote := func(cmd string) ([]string, error) {
		out, err := relayCommand(ctx, tr, authorizationCommand(r.Platform, cmd), strings.NewReader(r.PublicKey+"\n"+r.AuthorizationPath+"\n"))
		return strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), "\n"), err
	}
	if action == "revoke" {
		if err = phase("revocation"); err != nil {
			return err
		}
		if r.AuthorizationPath == "" {
			return errors.New("missing original remote authorization path")
		}
		lines, err := remote("revoke")
		if err != nil {
			return err
		}
		if len(lines) != 1 || lines[0] != "HEARTH_KEY_REMOVED" {
			return errors.New("SSH key removal was not confirmed")
		}
		r.RemoteMayContainKey = false
		return m.save(*r)
	}
	if err = phase("deployment"); err != nil {
		return err
	}
	if r.AuthorizationPath == "" {
		lines, err := remote("locate")
		if err != nil {
			return err
		}
		if len(lines) != 1 || !strings.HasPrefix(lines[0], "HEARTH_KEY_PATH:") {
			return errors.New("invalid remote key path")
		}
		path := strings.TrimPrefix(lines[0], "HEARTH_KEY_PATH:")
		if path == "" || len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") {
			return errors.New("invalid remote key path")
		}
		r.AuthorizationPath = path
	}
	r.RemoteMayContainKey = true
	if err = m.save(*r); err != nil {
		return err
	}
	lines, err := remote("install")
	if err != nil {
		return err
	}
	if len(lines) != 2 || (lines[0] != "HEARTH_KEY_PRESENT" && lines[0] != "HEARTH_KEY_INSERTED") || lines[1] != "HEARTH_KEY_PATH:"+r.AuthorizationPath {
		return errors.New("SSH key installation was not confirmed")
	}
	if err = phase("verification"); err != nil {
		return err
	}
	// Use the resolved route and trust policy, with a fresh connection whose only
	// client identity is the managed key. Require publickey authentication evidence.
	verification, err := exclusiveSSHConfig(ctx, target, dir)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(verification) }()
	// OpenSSH's own log is separate from remote stderr, which the server controls.
	log, err := os.CreateTemp(dir, "verify-log-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(log.Name()) }()
	if err = log.Close(); err != nil {
		return err
	}
	alias := r.Target.Host
	if r.Target.ConfigHost != nil {
		alias = *r.Target.ConfigHost
	}
	args = []string{"-v", "-E", log.Name(), "-F", verification, "-o", "Hostname=" + r.Host, "-p", strconv.Itoa(r.Port), "-l", r.Username, "--", alias}
	verifier, err := NewOpenSSHTransport(target, r.Config, m.connections.trustPath, m.helper, ask, args)
	if err != nil {
		return err
	}
	defer verifier.Close()
	if err = probe(verifier); err != nil {
		return err
	}
	evidence, err := os.Open(log.Name())
	if err != nil {
		return err
	}
	defer func() { _ = evidence.Close() }()
	logData, err := io.ReadAll(io.LimitReader(evidence, 1024*1024+1))
	if err != nil {
		return err
	}
	if len(logData) > 1024*1024 || !sshPublicKeySuccess.Match(logData) {
		return errors.New("SSH did not verify the dedicated key")
	}
	current, err := m.targets.Require(r.ConnectionProfileID)
	if err != nil {
		return err
	}
	cfg, err := ResolveSSHTarget(ctx, SSHExecutionTarget{Target: *current})
	if err != nil {
		return err
	}
	if !r.matches(*current, *cfg) {
		return errors.New("SSH destination changed during verification")
	}
	return ctx.Err()
}

var sshPublicKeySuccess = regexp.MustCompile(`(?m)^Authenticated to [^\r\n]+ using "publickey"\.\r?$`)

func exclusiveSSHConfig(ctx context.Context, target SSHExecutionTarget, dir string) (string, error) {
	args := append([]string{"-G"}, BuildSystemSSHArgs(target)[1:]...)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, FindSystemSSH(), args...)
	configureSSHCommand(cmd)
	out := &sshConfigOutput{cancel: cancel}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, line := range strings.Split(out.String(), "\n") {
		k, value, _ := strings.Cut(line, " ")
		if k == "proxyjump" && value != "none" {
			proxy, err := verificationJumpCommand(value)
			if err != nil {
				return "", err
			}
			b.WriteString("ProxyCommand " + proxy + "\n")
			continue
		}
		switch strings.ToLower(k) {
		case "", "identityfile", "certificatefile", "identityagent", "identitiesonly", "pubkeyauthentication", "passwordauthentication", "kbdinteractiveauthentication", "challengeresponseauthentication", "preferredauthentications", "gssapiauthentication", "hostbasedauthentication", "controlmaster", "controlpath", "controlpersist", "remotecommand", "requesttty", "localforward", "remoteforward", "dynamicforward", "forwardagent", "sessiontype", "stdinnull", "forkafterauthentication", "addkeystoagent", "clearallforwardings", "batchmode":
			continue
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("IdentityFile " + strconv.Quote(filepath.ToSlash(filepath.Join(dir, "identity"))) + "\nCertificateFile none\nIdentityAgent none\nIdentitiesOnly yes\nPubkeyAuthentication yes\nPreferredAuthentications publickey\nBatchMode yes\nForwardAgent no\nClearAllForwardings yes\nAddKeysToAgent no\n")
	f, err := os.CreateTemp(dir, "verify-config-*")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(b.String())
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// OpenSSH applies -F to jump subprocesses. Rebuild only the forwarding route so
// jump hosts retain their configured identities and the final host stays isolated.
func verificationJumpCommand(route string) (string, error) {
	hops := strings.Split(route, ",")
	last := hops[len(hops)-1]
	m := sshJumpAddress.FindStringSubmatch(last)
	if m == nil {
		return "", errors.New("invalid SSH jump host")
	}
	args := []string{FindSystemSSH(), "-W", "[%h]:%p"}
	if len(hops) > 1 {
		for _, hop := range hops[:len(hops)-1] {
			if !sshJumpAddress.MatchString(hop) {
				return "", errors.New("invalid SSH jump host")
			}
		}
		args = append(args, "-J", strings.Join(hops[:len(hops)-1], ","))
	}
	if m[1] != "" {
		args = append(args, "-l", m[1])
	}
	if m[3] != "" {
		args = append(args, "-p", m[3])
	}
	args = append(args, "--", strings.Trim(m[2], "[]"))
	for i, arg := range args {
		if runtime.GOOS == "windows" {
			args[i] = strconv.Quote(filepath.ToSlash(arg))
		} else {
			args[i] = posixQuote(arg)
		}
	}
	return strings.Join(args, " "), nil
}

var sshJumpAddress = regexp.MustCompile(`^(?:([a-zA-Z0-9._-]+)@)?(\[[0-9a-fA-F:]+\]|[A-Za-z0-9._-]+)(?::([0-9]+))?$`)
