package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	trust := filepath.Join(t.TempDir(), "known_hosts")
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
	for _, host := range []string{"", "host\n-oProxyCommand=bad", "host\x00"} {
		if _, err := OpenSSHForwardArgs(host, 80); err == nil {
			t.Fatal("invalid destination accepted")
		}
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

func TestSSHConfigParsingPreservesIdentityAndTrustBoundaries(t *testing.T) {
	t.Parallel()
	config, err := parseSSHGOutput("hostname host\nuser user\nport 22\nidentityfile \"~/key one\" %d/key\\ two\nidentityfile /keys/third\nidentityagent none\nproxycommand none\nproxyjump none\nuserknownhostsfile \"~/known hosts\" /etc/known\nhostkeyalias trusted-alias\nstricthostkeychecking yes\nidentitiesonly YES\n", "/isolated")
	if err != nil {
		t.Fatal(err)
	}
	if len(config.IdentityFiles) != 3 || config.IdentityFiles[0] != "/isolated/key one" || config.IdentityFiles[1] != "/isolated/key two" || config.ProxyCommand != nil || config.IdentityAgent == nil || *config.IdentityAgent != "none" || !config.IdentitiesOnly || config.HostKeyAlias == nil || *config.HostKeyAlias != "trusted-alias" || config.StrictHostKeyChecking != "yes" {
		t.Fatal("key or trust configuration changed")
	}
	if _, err = ParseSSHGOutput("hostname host\nport 2_2\n"); err == nil {
		t.Fatal("invalid destination port accepted")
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
	imported, err := manager.ImportDiscoveredConfig(discovered, []string{"PROD"})
	if err != nil {
		t.Fatal(err)
	}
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

// Discovery is a picker inventory, not effective wildcard evaluation. Duplicate
// named aliases retain their first position but use their last declaration.
func TestSSHDiscoveryMaintainsAliasOwnershipAndSearchCounts(t *testing.T) {
	t.Parallel()
	contents := "Host FIRST second * !excluded wild?\n HostName ignored-by-duplicate\n User developer\nHost first\n HostName final.example\n Port 0\n Port 2222\n Port 3333\nHost quoted\n IdentityFile ~/key\n"
	hosts := DiscoverSSHHostsInExpandedConfig(contents, "/isolated", "fallback", nil)
	if len(hosts) != 3 || hosts[0].Alias != "first" || hosts[0].Hostname != "final.example" || hosts[0].Port != 2222 || hosts[0].Username != "fallback" || hosts[1].Alias != "second" {
		t.Fatal("discovery applied wildcard or merged duplicate declarations")
	}
	for i := 0; i < 110; i++ {
		hosts = append(hosts, c.SSHConfigHostSummary{Alias: fmt.Sprintf("extra-%03d", i), Hostname: "extra.example", Port: 22, Username: "user"})
	}
	result, err := FilterSSHConfigHosts(hosts, "EXTRA")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hosts) != 100 || result.MatchCount != 110 || result.TotalHostCount != 113 || !result.HasMore {
		t.Fatal("search hid remaining hosts or reported wrong count")
	}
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

func TestSSHIncludeReadLimitsPreventPartialImport(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	root := t.TempDir()
	config := filepath.Join(root, "config")
	if err := os.WriteFile(config, []byte("Host would-import\nInclude huge\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "huge"), []byte(strings.Repeat("x", 1024*1024)), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := manager.ImportConfig(SSHConfigDiscovery{ConfigPath: config, Glob: filepath.Glob}, nil)
	requireSSHCode(t, err, "SSH_CONFIG_TOO_LARGE")
	targets, err := manager.List()
	if err != nil || len(targets) != 0 {
		t.Fatal("oversized Include graph partially imported profiles")
	}
}

func TestSSHIncludeDepthAndFileBudgetMatchAdmission(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := 0; i < 19; i++ {
		contents := fmt.Sprintf("Host depth-%d\nInclude %d\n", i, i+1)
		if err := os.WriteFile(filepath.Join(root, fmt.Sprint(i)), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	contents, err := ReadExpandedSSHConfig(filepath.Join(root, "0"), root, filepath.Glob)
	if err != nil {
		t.Fatal(err)
	}
	hosts := DiscoverSSHHostsInExpandedConfig(contents, root, "user", nil)
	if len(hosts) != 17 || hosts[16].Alias != "depth-16" {
		t.Fatal("Include depth changed")
	}
	var config strings.Builder
	for i := 0; i < 130; i++ {
		name := fmt.Sprintf("host-%03d", i)
		config.WriteString("Include " + name + "\n")
		if err := os.WriteFile(filepath.Join(root, name), []byte("Host "+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(root, "config")
	if err := os.WriteFile(main, []byte(config.String()), 0600); err != nil {
		t.Fatal(err)
	}
	contents, err = ReadExpandedSSHConfig(main, root, filepath.Glob)
	if err != nil {
		t.Fatal(err)
	}
	hosts = DiscoverSSHHostsInExpandedConfig(contents, root, "user", nil)
	if len(hosts) != 127 {
		t.Fatalf("root was not counted in 128-file bound: %d", len(hosts))
	}
}

// Wildcard-discovered directory links must not import a second destination
// graph, while an explicitly named link remains an intentional Include target.
func TestNativeSSHGlobKeepsExplicitAndWildcardLinkOwnership(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	directory := filepath.Join(root, "config-dir")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"host.conf", ".private.conf"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("Host test\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(directory, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	paths, err := NativeSSHIncludeGlob(filepath.Join(root, "*", "*.conf"))
	if err != nil || len(paths) != 1 || paths[0] != filepath.Join(directory, "host.conf") {
		t.Fatalf("wildcard changed graph ownership: %v %v", paths, err)
	}
	paths, err = NativeSSHIncludeGlob(filepath.Join(link, "*.conf"))
	if err != nil || len(paths) != 1 || paths[0] != filepath.Join(link, "host.conf") {
		t.Fatalf("explicit link lost intended target: %v %v", paths, err)
	}
	paths, err = NativeSSHIncludeGlob(filepath.Join(root, "**", ".private.conf"))
	if err != nil || len(paths) != 1 || paths[0] != filepath.Join(directory, ".private.conf") {
		t.Fatal("explicit hidden config lost")
	}
}

// A grouped Include must import only explicitly selected names, including an
// explicitly named hidden config, and repeated empty branches must terminate.
func TestSSHGroupedIncludePreservesExplicitFileSelection(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"a.conf", "aa.conf", "b.conf", "c.conf", ".private.conf", "😀.conf"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("Host target\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := NativeSSHIncludeGlob(filepath.Join(root, "@(.private|a|@(b)).conf"))
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]bool{}
	for _, path := range paths {
		selected[filepath.Base(path)] = true
	}
	if len(selected) != 3 || !selected[".private.conf"] || !selected["a.conf"] || !selected["b.conf"] {
		t.Fatal("grouped include selected unintended config")
	}
	paths, err = NativeSSHIncludeGlob(filepath.Join(root, "+(|a).conf"))
	if err != nil || len(paths) != 2 {
		t.Fatal("empty alternative repeated incorrectly")
	}
	paths, err = NativeSSHIncludeGlob(filepath.Join(root, "@(?|x).conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if filepath.Base(path) == "😀.conf" {
			t.Fatal("UTF-16 single-unit selector matched a surrogate pair")
		}
	}
}

// Negated Includes must exclude the entire destination filename, including its
// suffix; substring-only exclusions could import a disabled or retired target.
func TestSSHNegativeIncludeExcludesWholeConfigDestination(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"prod.conf", "retired.conf", "production.conf", "dev.conf", "prod.conf.bak", ".private.conf"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("Host target\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := NativeSSHIncludeGlob(filepath.Join(root, "!(prod|retired).conf"))
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]bool{}
	for _, path := range paths {
		selected[filepath.Base(path)] = true
	}
	if len(selected) != 2 || !selected["production.conf"] || !selected["dev.conf"] {
		t.Fatal("negated config selector imported excluded or backup destinations")
	}
}

// The full Include-to-SQLite path must select the intended ASCII/Unicode
// destination set, and reimport must preserve the identities used by worktrees.
func TestSSHNativeGlobDiscoveryImportsSelectedUnicodeProfiles(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	root := t.TempDir()
	parts := filepath.Join(root, "parts")
	if err := os.Mkdir(parts, 0700); err != nil {
		t.Fatal(err)
	}
	for filename, alias := range map[string]string{"node1.conf": "ascii-host", "node９.conf": "unicode-host", "other.conf": "unselected-host"} {
		if err := os.WriteFile(filepath.Join(parts, filename), []byte("Host "+alias+"\n HostName "+alias+".invalid\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(root, "config")
	write := func(pattern string) {
		t.Helper()
		if err := os.WriteFile(config, []byte("Include parts/"+pattern+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	discovery := NewSSHConfigDiscovery(config)
	write("@(node)[0-9].conf")
	imported, err := manager.ImportConfig(discovery, nil)
	if err != nil || len(imported) != 1 || imported[0].Label != "ascii-host" {
		t.Fatalf("ASCII import selection failed: %v", err)
	}
	id := imported[0].ID
	write("@(node)[[:digit:]].conf")
	listed, err := manager.ListConfigHosts(discovery, "")
	if err != nil || len(listed.Hosts) != 2 {
		t.Fatalf("Unicode discovery failed: %v", err)
	}
	imported, err = manager.ImportConfig(discovery, nil)
	if err != nil || len(imported) != 2 {
		t.Fatalf("Unicode import failed: %v", err)
	}
	var asciiID string
	for _, target := range imported {
		if target.Label == "ascii-host" {
			asciiID = target.ID
		}
	}
	if asciiID != id {
		t.Fatal("reimport changed bound profile identity")
	}
	all, err := manager.List()
	if err != nil || len(all) != 2 {
		t.Fatal("native Include imported an unselected target")
	}
}
