package main

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/ownership"
)

const appName = "Hearth Dev.app"

const appIconDir = desktopDir + "/assets"

var stableVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var signingIdentity = regexp.MustCompile(`\b([A-F0-9]{40})\b\s+"Apple Development:[^"]+"`)

type updateBuild struct {
	version, feed, key, slot string
}

func desktopVersion(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, desktopDir, "VERSION"))
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(raw))
	if !stableVersion.MatchString(version) {
		return "", errors.New("a stable Hearth version is required")
	}
	return version, nil
}

func runDevelopment(root string, args []string) error {
	var desktopArgs []string
	var buildOnly, validate bool
	for _, arg := range args {
		switch arg {
		case "--build-only":
			buildOnly = true
		case "--update-validation":
			validate = true
		default:
			desktopArgs = append(desktopArgs, arg)
		}
	}
	var dataRoot string
	for i, arg := range desktopArgs {
		flag, value, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if flag != "data-root" || !strings.HasPrefix(arg, "-") {
			continue
		}
		if assigned {
			dataRoot = value
		} else if i+1 < len(desktopArgs) {
			dataRoot = desktopArgs[i+1]
		} else {
			return errors.New("--data-root requires a directory")
		}
		break
	}
	var update *updateBuild
	if validate {
		if !windowTestsEnabled() {
			return nil
		}
		update = &updateBuild{os.Getenv("HEARTH_VALIDATE_UPDATE_VERSION"), os.Getenv("HEARTH_VALIDATE_UPDATE_FEED"), os.Getenv("HEARTH_VALIDATE_UPDATE_KEY"), os.Getenv("HEARTH_VALIDATE_UPDATE_SLOT")}
		if update.slot == "" {
			update.slot = "current"
		}
	}
	path, err := buildDevelopment(root, dataRoot, update)
	if err != nil {
		return err
	}
	fmt.Println(path)
	if buildOnly {
		return nil
	}
	if runtime.GOOS == "darwin" {
		return command(root, "/usr/bin/open", append([]string{"-W", path, "--args"}, desktopArgs...)...).Run()
	}
	return command(root, filepath.Join(path, executable("hearth")), desktopArgs...).Run()
}

func executable(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func buildDevelopment(root, dataRoot string, update *updateBuild) (string, error) {
	target, err := readDeployment(true)
	if err != nil {
		return "", err
	}
	// Apart from a release, so that both can be installed.
	target.appID += ".dev"
	slot := "desktop"
	version, err := desktopVersion(root)
	if err != nil {
		return "", err
	}
	environment := ""
	var updateFlags []string
	if update != nil {
		if !filepath.IsAbs(dataRoot) {
			return "", errors.New("update validation requires an isolated absolute data root")
		}
		feed, err := url.Parse(update.feed)
		key, keyErr := base64.StdEncoding.DecodeString(update.key)
		if err != nil || feed.Scheme != "http" || feed.User != nil || (feed.Hostname() != "127.0.0.1" && feed.Hostname() != "::1") || keyErr != nil || len(key) != 32 || strings.ContainsAny(update.feed, " \t\r\n'\"") {
			return "", errors.New("update validation requires a loopback feed and an ephemeral Ed25519 public key")
		}
		if !stableVersion.MatchString(update.version) || (update.slot != "next" && update.slot != "current") {
			return "", errors.New("invalid update validation version or slot")
		}
		target.appID += ".update-validation"
		slot, version = "update-validation-"+update.slot, update.version
		environment = "<key>LSEnvironment</key><dict><key>HEARTH_RUN_WINDOW_TESTS</key><string>1</string><key>HEARTH_VALIDATE_APP_UPDATES</key><string>1</string></dict>"
		updateFlags = []string{"-X github.com/egoist/mygo.production=1", "-X github.com/egoist/mygo.packageUpdateFeed=" + update.feed, "-X github.com/egoist/mygo.packageUpdateKey=" + update.key}
	} else if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" && os.Getenv("HEARTH_VALIDATE_SETTINGS") == "1" {
		environment = "<key>LSEnvironment</key><dict><key>HEARTH_RUN_WINDOW_TESTS</key><string>1</string><key>HEARTH_VALIDATE_SETTINGS</key><string>1</string></dict>"
	}
	directory := filepath.Join(root, ".build", slot)
	lock, err := ownership.Acquire(filepath.Join(root, ".build", "development-lock"))
	if errors.Is(err, ownership.ErrInUse) {
		return "", errors.New("another Hearth development build is running")
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = lock.Close() }()
	bundle, bin, resources := directory, directory, directory
	var contents string
	var identity string
	if runtime.GOOS == "darwin" {
		bundle = filepath.Join(directory, appName)
		contents = filepath.Join(bundle, "Contents")
		bin, resources = filepath.Join(contents, "MacOS"), filepath.Join(contents, "Resources")
		identity, err = macSigningIdentity(root)
		if err != nil {
			return "", err
		}
	}
	for _, dir := range []string{bin, resources} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return "", err
		}
	}
	if runtime.GOOS != "darwin" {
		if err := packageCEF(root, runtime.GOARCH, resources, "", ""); err != nil {
			return "", err
		}
	}
	terminal, err := terminalLibrary(root, runtime.GOOS+"-"+runtime.GOARCH)
	if err != nil {
		return "", err
	}
	err = stageDesktopResources(root, resources, true)
	if err != nil {
		return "", err
	}
	if contents != "" {
		if err := copyFile(filepath.Join(root, appIconDir, "Hearth.icns"), filepath.Join(resources, "Hearth.icns")); err != nil {
			return "", err
		}
		body := plistStrings("CFBundleExecutable", "hearth", "CFBundleIdentifier", target.appID, "CFBundleName", "Hearth Dev", "CFBundleDisplayName", "Hearth Dev", "CFBundlePackageType", "APPL", "CFBundleShortVersionString", version, "CFBundleVersion", version, "CFBundleDevelopmentRegion", "en", "CFBundleIconFile", "Hearth")
		body += plistStrings(
			bluetoothUsageDescriptionKey, bluetoothUsageDescription,
			localNetworkUsageDescriptionKey, localNetworkUsageDescription,
		)
		body += "<key>CFBundleLocalizations</key><array><string>en</string><string>ja</string><string>zh-Hans</string><string>zh-Hant</string></array>" + environment
		if err := writePlist(filepath.Join(contents, "Info.plist"), body); err != nil {
			return "", err
		}
	}
	if runtime.GOOS == "windows" {
		// Explorer, the taskbar and MyGo's default window icon read icon
		// resource 1 from the executable.
		syso, err := writeWindowsResources(root, version)
		if err != nil {
			return "", err
		}
		defer func() { _ = os.Remove(syso) }()
	}
	ldflags := append([]string{"-X main.developmentBuild=1", target.ldflags(), "-X github.com/egoist/mygo.packageVersion=" + version, "-X github.com/egoist/mygo.packageIdentifier=" + target.appID}, updateFlags...)
	if runtime.GOOS == "windows" {
		// As in a release: a console program opens a console window, and closing
		// that window ends Hearth.
		ldflags = append(ldflags, "-H=windowsgui")
	}
	goBin := filepath.Join(directory, "go-bin")
	if err := installDevelopmentGo(root, goBin, strings.Join(ldflags, " "), target.ldflags()); err != nil {
		return "", err
	}
	statePath := filepath.Join(directory, "build-state.json")
	var prev developmentBuildState
	_ = readJSON(statePath, &prev)
	next := developmentBuildState{Identity: identity, Files: make(map[string]developmentArtifact)}
	sources := []developmentFile{{source: terminal, destination: filepath.Join(resources, filepath.Base(terminal)), sign: true}}
	for _, name := range []string{"hearth-ssh-askpass", "hearth-runtime", "hearth"} {
		sources = append(sources, developmentFile{
			source:      filepath.Join(goBin, executable(filepath.Base(desktopCommandPackage(name)))),
			destination: filepath.Join(bin, executable(name)), sign: name != "hearth",
		})
	}
	simulatorFiles, err := simulatorBundleFiles(root, runtime.GOARCH, bin, resources, false)
	if err != nil {
		return "", err
	}
	sources = append(sources, simulatorFiles...)
	changed, err := stageDevelopmentFiles(root, sources, prev, &next)
	if err != nil {
		return "", err
	}
	launchConfig := filepath.Join(resources, "dev-launch.json")
	if dataRoot != "" {
		if err := writeJSON(launchConfig, struct{ DataRoot string }{dataRoot}, ""); err != nil {
			return "", err
		}
	} else if err := os.Remove(launchConfig); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if contents != "" {
		bundleVerified, err := stageDevelopmentCEF(root, bundle, identity, target.appID, filepath.Join(directory, "cef-state"), changed)
		if err != nil {
			return "", err
		}
		if !bundleVerified {
			if err := sealDevelopmentBundle(root, bundle, identity, target.appID); err != nil {
				return "", err
			}
		}
	}
	// The outer signature covers the main executable and can alter its bytes.
	main := filepath.Join(bin, executable("hearth"))
	record := next.Files[main]
	record.Output, _, err = fileDigest(main)
	if err != nil {
		return "", err
	}
	next.Files[main] = record
	if err := writeJSON(statePath, next, "  "); err != nil {
		return "", err
	}
	return bundle, nil
}

func stageDesktopResources(root, resources string, localBuild bool) error {
	targets := relayTargets
	var cache string
	if localBuild && os.Getenv("HEARTH_HOST_ONLY_RELAY") == "1" {
		targets = []string{runtime.GOOS + "-" + runtime.GOARCH}
		cache = filepath.Join(root, ".build", "host-relay")
	}
	relay, manifest, err := buildRelay(root, cache, targets)
	if err != nil {
		return err
	}
	relayDestination := filepath.Join(resources, "relay")
	if err := os.MkdirAll(relayDestination, 0755); err != nil {
		return err
	}
	for _, artifact := range manifest.Artifacts {
		destination := filepath.Join(relayDestination, artifact.File)
		if !verifiedFile(destination, artifact.SHA256) {
			if err := copyFile(filepath.Join(relay, artifact.File), destination); err != nil {
				return err
			}
		}
	}
	if err := copyFile(filepath.Join(relay, "manifest.json"), filepath.Join(relayDestination, "manifest.json")); err != nil {
		return err
	}
	for _, source := range []string{"third-party/script-discovery-NOTICES.txt", "third-party/animateicons-LICENSE.txt", "third-party/NotoSansCJK-OFL.txt"} {
		if err := copyFile(filepath.Join(root, desktopDir, source), filepath.Join(resources, filepath.Base(source))); err != nil {
			return err
		}
	}
	if runtime.GOOS == "windows" {
		// Notifications show it beside the application name.
		return copyFile(filepath.Join(root, desktopDir, "internal/assets/app-icon/windows/Hearth.png"), filepath.Join(resources, "Hearth.png"))
	}
	return nil
}

// terminalLibrary returns the verified terminal library MyGo binds on target.
func terminalLibrary(root, target string) (string, error) {
	cmd := command(root, "go", "list", "-f", "{{.Dir}}", "github.com/egoist/mygo/plugins/terminal")
	cmd.Stdout = nil
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var manifest struct {
		Libraries []struct {
			Files map[string]struct{ Name, URL, SHA256 string }
		}
	}
	if err := readJSON(filepath.Join(strings.TrimSpace(string(output)), "mygo-plugin.json"), &manifest); err != nil {
		return "", err
	}
	if len(manifest.Libraries) == 0 {
		return "", errors.New("the MyGo Terminal manifest has no libraries")
	}
	library, ok := manifest.Libraries[0].Files[target]
	if !ok {
		return "", fmt.Errorf("no bundled Ghostty library for %s", target)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	cached := filepath.Join(cache, "mygo", "natives", library.SHA256, library.Name)
	if verifiedFile(cached, library.SHA256) {
		return cached, nil
	}
	// Signing changes the bundled library bytes. Keep a verified unsigned copy
	// so rebuilding another slot can reuse the same download.
	download := filepath.Join(root, ".build", "ghostty", library.SHA256, library.Name)
	if err := os.MkdirAll(filepath.Dir(download), 0755); err != nil {
		return "", err
	}
	if !verifiedFile(download, library.SHA256) {
		if err := downloadVerified(library.URL, download, library.SHA256); err != nil {
			return "", err
		}
	}
	return download, nil
}

func macSigningIdentity(root string) (string, error) {
	if identity := os.Getenv("HEARTH_SIGN_IDENTITY"); identity != "" {
		if identity == "-" {
			return identity, nil
		}
		return resolveMacSigningIdentity(root, identity)
	}
	cmd := command(root, "/usr/bin/security", "find-identity", "-v", "-p", "codesigning")
	cmd.Stdout = nil
	data, _ := cmd.Output()
	candidates := signingIdentity.FindAllSubmatch(data, -1)
	if len(candidates) == 1 {
		return string(candidates[0][1]), nil
	}
	fmt.Fprintln(os.Stderr, "Using ad-hoc signing. Set HEARTH_SIGN_IDENTITY for a stable macOS permission identity.")
	return "-", nil
}

func resolveMacSigningIdentity(root, selector string) (string, error) {
	// Let codesign resolve names and Keychain identity preferences. Use
	// the resulting leaf certificate for both signing and cache identity.
	dir, err := os.MkdirTemp("", "hearth-signing-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	probe := filepath.Join(dir, "probe")
	if err := copyFile("/usr/bin/true", probe); err != nil {
		return "", err
	}
	if err := command(root, "/usr/bin/codesign", "--force", "--sign", selector, "--timestamp=none", probe).Run(); err != nil {
		return "", fmt.Errorf("resolve HEARTH_SIGN_IDENTITY: %w", err)
	}
	prefix := filepath.Join(dir, "cert")
	if err := command(root, "/usr/bin/codesign", "--display", "--extract-certificates="+prefix, probe).Run(); err != nil {
		return "", fmt.Errorf("extract signing certificate: %w", err)
	}
	leaf, err := os.ReadFile(prefix + "0")
	if err != nil {
		return "", err
	}
	// codesign accepts a SHA-1 certificate fingerprint as an identity selector.
	return fmt.Sprintf("%X", sha1.Sum(leaf)), nil
}

func plistStrings(fields ...string) string {
	var out strings.Builder
	for i := 0; i < len(fields); i += 2 {
		out.WriteString("<key>" + fields[i] + "</key><string>")
		_ = xml.EscapeText(&out, []byte(fields[i+1]))
		out.WriteString("</string>")
	}
	return out.String()
}

func writePlist(path, content string) error {
	return os.WriteFile(path, []byte(`<?xml version="1.0"?><plist version="1.0"><dict>`+content+"</dict></plist>"), 0644)
}
