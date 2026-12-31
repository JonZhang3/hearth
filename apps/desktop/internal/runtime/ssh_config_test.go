package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Exec and forwarding must enforce the same trust store even when the user's
// config disables checking. -G exercises the real parser without connecting.
func TestOpenSSHChannelTrustPolicy(t *testing.T) {
	t.Parallel()
	ssh := FindSystemSSH()
	if ssh == "" {
		t.Skip("system OpenSSH unavailable")
	}
	target := SSHExecutionTarget{Target: c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Source: "manual", Host: "hearth-policy.invalid", Username: "hearth", Port: 2222}}}
	trust := filepath.Join(t.TempDir(), "known hosts") // As under a user name with a space.
	for _, strict := range []string{"no", "true"} {
		for _, forward := range []bool{false, true} {
			var forwarding []string
			if forward {
				forwarding, _ = OpenSSHForwardArgs("::1", 8080)
			}
			args := OpenSSHLaunchArgs(target, c.SSHResolvedConfig{StrictHostKeyChecking: strict, UserKnownHostsFiles: []string{"none", trust}}, trust, "", forwarding, nil)
			output, err := exec.Command(ssh, append([]string{"-G"}, args...)...).Output()
			if err != nil {
				t.Fatal(err)
			}
			config, err := ParseSSHGOutput(string(output))
			if err != nil {
				t.Fatal(err)
			}
			want := "ask"
			if strict == "true" {
				want = "true"
			}
			if config.StrictHostKeyChecking != want || len(config.UserKnownHostsFiles) != 1 || config.UserKnownHostsFiles[0] != trust {
				t.Fatalf("trust policy lost: %#v", config)
			}
		}
	}
	// ssh lists the files without quotes. A second one named relative to a folder
	// must not cost the first, nor a space in a name split it.
	for _, second := range []string{"relative/known_hosts", trust + "2"} {
		if err := os.WriteFile(trust, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command(ssh, "-G", "-F", "none", "-o", "UserKnownHostsFile="+quoteSSHOptionPath(trust)+" "+quoteSSHOptionPath(second), "hearth-policy.invalid").Output()
		if err != nil {
			t.Fatal(err)
		}
		config, err := ParseSSHGOutput(string(output))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(config.UserKnownHostsFiles, []string{trust, second}) {
			t.Fatalf("trust files read as %q", config.UserKnownHostsFiles)
		}
	}
	for _, host := range []string{"", "host\n-oProxyCommand=bad", "host\x00"} {
		if _, err := OpenSSHForwardArgs(host, 80); err == nil {
			t.Fatal("invalid destination accepted")
		}
	}
}

// A host must connect whatever its SSH config has for the person's own sessions:
// a port forward that such a session already holds, or a command to run.
func TestSSHConfigForOwnSessionsDoesNotReachHearth(t *testing.T) {
	t.Parallel()
	ssh := FindSystemSSH()
	if ssh == "" {
		t.Skip("system OpenSSH unavailable")
	}
	config := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(config, []byte("Host devbox\n  LocalForward 5432 localhost:5432\n  ExitOnForwardFailure yes\n  RemoteCommand tmux attach\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := OpenSSHLaunchArgs(SSHExecutionTarget{}, c.SSHResolvedConfig{}, "/trust", "", nil, []string{"-F", config, "--", "devbox"})
	output, err := exec.Command(ssh, append([]string{"-G"}, args...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	effective := strings.ReplaceAll(strings.ToLower(string(output)), "\r\n", "\n")
	if !strings.Contains(effective, "clearallforwardings yes\n") || strings.Contains(effective, "remotecommand tmux") {
		t.Fatalf("the person's session settings apply to Hearth:\n%s", output)
	}
}

// OpenSSH counts the time a person takes to sign in to a jump host as time to
// connect to the host behind it. Only a host reached directly may be given up on
// quickly, and a limit the person configured is theirs.
func TestSigningInToAJumpHostIsNotCutShort(t *testing.T) {
	t.Parallel()
	ssh := FindSystemSSH()
	if ssh == "" {
		t.Skip("system OpenSSH unavailable")
	}
	const signIn = 180 // Seconds a person has to sign in.
	timeout := func(args []string) int {
		t.Helper()
		output, err := exec.Command(ssh, append([]string{"-G"}, args...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		config, err := ParseSSHGOutput(string(output))
		if err != nil {
			t.Fatal(err)
		}
		if config.ConnectTimeout == nil {
			return 0
		}
		return *config.ConnectTimeout
	}
	manual := func(change func(*c.SSHTargetFields)) []string {
		fields := c.SSHTargetFields{Source: "manual", Host: "hearth-policy.invalid", Username: "hearth", Port: 22}
		change(&fields)
		return OpenSSHLaunchArgs(SSHExecutionTarget{Target: c.SSHTarget{SSHTargetFields: fields}}, c.SSHResolvedConfig{}, "/trust", "", nil, nil)
	}
	if direct := timeout(manual(func(*c.SSHTargetFields) {})); direct <= 0 || direct >= 60 {
		t.Fatalf("a host that does not answer keeps the person waiting %d s", direct)
	}
	one, two, command := "a@one.invalid", "a@one.invalid,b@two.invalid", "nc one.invalid 22"
	for name, args := range map[string][]string{
		"jump host":     manual(func(f *c.SSHTargetFields) { f.ProxyJump = &one }),
		"jump hosts":    manual(func(f *c.SSHTargetFields) { f.ProxyJump = &two }),
		"proxy command": manual(func(f *c.SSHTargetFields) { f.ProxyCommand = &command }),
		"imported jump": OpenSSHLaunchArgs(SSHExecutionTarget{Target: c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Source: "ssh-config", Host: "hearth-policy.invalid"}}}, c.SSHResolvedConfig{ProxyJump: &one}, "/trust", "", nil, nil),
	} {
		if got := timeout(args); got < signIn {
			t.Errorf("%s: signing in is cut off after %d s", name, got)
		}
	}
	// The second hop waits for the sign-in to the first, which is reached directly.
	route, err := sshJumpCommand(two, []string{"-F", "none"})
	if err != nil {
		t.Fatal(err)
	}
	outer, inner, _ := strings.Cut(route, "ProxyCommand=")
	if !strings.Contains(outer, "ConnectTimeout=900") || !strings.Contains(inner, "ConnectTimeout=15") {
		t.Fatalf("the hops have the wrong limits: %s", route)
	}
	own := 40
	args := OpenSSHLaunchArgs(SSHExecutionTarget{Target: c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Source: "ssh-config", Host: "hearth-policy.invalid"}}}, c.SSHResolvedConfig{ConnectTimeout: &own}, "/trust", "", nil, nil)
	if strings.Contains(strings.Join(args, " "), "ConnectTimeout") {
		t.Fatal("the person's own limit was replaced")
	}
}

// Manual profiles must not inherit a user's wildcard destination, proxy or
// authentication configuration. Managed keys must remain Runtime-only.
func TestSSHManualResolutionAndManagedIdentityOwnership(t *testing.T) {
	t.Parallel()
	if FindSystemSSH() == "" {
		t.Skip("system OpenSSH unavailable")
	}
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	identity := "/tmp/hearth key not present"
	only := false
	target, err := manager.Add(c.SSHTargetFields{Label: "isolated", Source: "manual", Host: "hearth-config-reference.invalid", Port: 2222, Username: "hearth_reference", IdentityFile: &identity, IdentitiesOnly: &only})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	manager.SetIdentityResolver(func(profile c.SSHTarget, config *c.SSHResolvedConfig) (string, error) {
		calls++
		if profile.ID != target.ID || config.Hostname != target.Host || config.Port != 2222 || config.User == nil || *config.User != target.Username {
			t.Error("overlay received wrong destination")
		}
		return "/tmp/runtime-managed-key", nil
	})
	execution, config, err := manager.ResolveExecutionTarget(context.Background(), target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || execution.ManagedIdentityFile != "/tmp/runtime-managed-key" || config.ProxyCommand != nil || config.ProxyJump != nil || config.IdentitiesOnly {
		t.Fatal("manual resolution or overlay ownership changed")
	}
	args := BuildSystemSSHArgs(execution)
	joined := strings.Join(args, "|")
	if !strings.Contains(joined, "-F|none") || !strings.Contains(joined, "IdentitiesOnly=yes") || strings.Contains(joined, "IdentitiesOnly=no") {
		t.Fatal("managed key can be displaced by unrelated agent identities")
	}
	saved, err := manager.Require(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(saved)
	if strings.Contains(string(raw), "runtime-managed-key") {
		t.Fatal("managed private-key path persisted")
	}
}

// Reimport must update the same connection identity while retaining omitted
// options; existing worktree bindings may still point at that identity.
func TestSSHImportPreservesExistingProfileAndExplicitSelection(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	alias := "Prod"
	identity := "/existing/key"
	agent := "/existing/agent"
	original, err := manager.Add(c.SSHTargetFields{Label: "old", Source: "ssh-config", ConfigHost: &alias, Host: "old.example", Port: 22, Username: "old", IdentityFile: &identity, IdentityAgent: &agent})
	if err != nil {
		t.Fatal(err)
	}
	manual, err := manager.Add(c.SSHTargetFields{Label: "manual", Source: "manual", Host: "unchanged.example", Port: 22, Username: "user"})
	if err != nil {
		t.Fatal(err)
	}
	discovered := DiscoverSSHHostsInExpandedConfig("Host prod\n HostName new.example\n User new-user\nHost other\n HostName other.example\n", "/isolated", "fallback", []c.SSHTarget{*original, *manual})
	result, err := manager.importDiscoveredConfig(discovered, []string{"PROD"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	imported := result.Targets
	if len(imported) != 1 || imported[0].ID != original.ID || imported[0].CreatedAt != original.CreatedAt || imported[0].Label != original.Label || imported[0].Host != "new.example" || imported[0].IdentityFile == nil || *imported[0].IdentityFile != identity || imported[0].IdentityAgent == nil || *imported[0].IdentityAgent != agent {
		t.Fatal("reimport replaced identity or cleared omitted settings")
	}
	all, err := manager.List()
	if err != nil || len(all) != 2 {
		t.Fatal("explicit selection imported an unselected host")
	}
	saved, err := manager.Require(manual.ID)
	if err != nil || saved.Host != manual.Host {
		t.Fatal("import changed unrelated manual profile")
	}
}

// A connected host keeps the settings it is connected with, and the person hears
// of it only if the config differs. It must not keep other hosts from importing.
func TestSSHImportLeavesConnectedHostsAlone(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	importing := func(config string, connected ...string) *c.SSHTargetImportResult {
		t.Helper()
		result, err := manager.importDiscoveredConfig(DiscoverSSHHostsInExpandedConfig(config, "/isolated", "user", nil), nil, func(id string) (func(), error) {
			target, err := manager.Require(id)
			if err == nil && slices.Contains(connected, *target.ConfigHost) {
				err = sshPromptError("SSH_TARGET_REMOVE_BLOCKED", "connected")
			}
			return func() {}, err
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	importing("Host live\n HostName live.example\nHost idle\n HostName idle.example\n")
	if result := importing("Host live\n HostName live.example\nHost idle\n HostName idle.example\nHost fresh\n", "live"); len(result.InUse) != 0 || len(result.Targets) != 3 {
		t.Fatal("an unchanged connected host got in the way of a new one", result)
	}
	result := importing("Host live\n HostName moved.example\nHost idle\n HostName moved.example\nHost last\n", "live")
	if len(result.InUse) != 1 || *result.InUse[0].ConfigHost != "live" {
		t.Fatal("the host that kept its settings was not reported", result.InUse)
	}
	all, err := manager.List()
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[string]string{}
	for _, target := range all {
		hosts[*target.ConfigHost] = target.Host
	}
	if want := map[string]string{"live": "live.example", "idle": "moved.example", "fresh": "fresh", "last": "last"}; !maps.Equal(hosts, want) {
		t.Fatal("import changed a connected host or skipped another", hosts)
	}
}

// Removing an explicit key must survive reopening the profile and must not
// change the login identity or the host to which existing bindings refer.
func TestSSHProfileCanRemoveIdentityOverride(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	path := "/fixture/identity"
	profile, err := manager.Add(c.SSHTargetFields{Source: "manual", Label: "Test", Host: "example.invalid", Port: 2222, Username: "user", IdentityFile: &path})
	if err != nil {
		t.Fatal(err)
	}
	empty := ""
	if _, err = manager.Update(profile.ID, c.SSHTargetUpdate{IdentityFile: &empty}); err != nil {
		t.Fatal(err)
	}
	saved, err := manager.Require(profile.ID)
	if err != nil || saved.IdentityFile != nil || saved.Host != profile.Host || saved.Username != profile.Username || saved.Port != profile.Port {
		t.Fatal("editing the key retained it or changed the destination", err)
	}
}

// An imported host without a user must show the one OpenSSH signs in as.
func TestSSHImportNamesTheUserOpenSSHUses(t *testing.T) {
	t.Parallel()
	ssh := FindSystemSSH()
	if ssh == "" {
		t.Skip("system OpenSSH unavailable")
	}
	output, err := exec.Command(ssh, "-F", "none", "-G", "--", "hearth-user.invalid").Output()
	if err != nil {
		t.Fatal(err)
	}
	if user := sshDefaultUsername(); !slices.Contains(strings.Split(strings.ReplaceAll(string(output), "\r", ""), "\n"), "user "+user) {
		t.Fatalf("import would show %q", user)
	}
}

// A config that cannot be read must not pass for one that names no hosts.
func TestSSHImportReportsAnUnreadableConfig(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	dir := t.TempDir()
	if result, err := manager.ImportConfigWithReservation(NewSSHConfigDiscovery(filepath.Join(dir, "missing")), nil, nil); err != nil || len(result.Targets) != 0 {
		t.Fatal("a missing config is not empty", err)
	}
	_, err := manager.ImportConfigWithReservation(NewSSHConfigDiscovery(dir), nil, nil)
	requireSSHCode(t, err, "SSH_CONFIG_UNREADABLE")
}

// Cyclic and duplicate Includes must not duplicate imported profiles or execute
// directives. File order determines which duplicate destination is selected.
func TestSSHIncludeGraphPreservesOrderAndStopsCycles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	parts := filepath.Join(root, "parts")
	if err := os.Mkdir(parts, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(root, "config")
	write(main, "Include parts/*.conf\nInclude \"space file\" missing\nHost end\n")
	write(filepath.Join(parts, "b.conf"), "Host shared\n HostName final.example\nInclude ../config\n")
	write(filepath.Join(parts, "a.conf"), "Host shared\n HostName old.example\nHost first\n")
	write(filepath.Join(root, "space file"), "Host spaced\n")
	// This adapter is only for these basic-pattern fixtures; it is not the native
	// Node-compatible production glob implementation.
	contents, err := ReadExpandedSSHConfig(main, root, filepath.Glob)
	if err != nil {
		t.Fatal(err)
	}
	hosts := DiscoverSSHHostsInExpandedConfig(contents, root, "user", nil)
	if len(hosts) != 4 || hosts[0].Alias != "shared" || hosts[0].Hostname != "final.example" || hosts[1].Alias != "first" || hosts[2].Alias != "spaced" || hosts[3].Alias != "end" {
		t.Fatalf("Include ownership/order changed: %+v", hosts)
	}
}
