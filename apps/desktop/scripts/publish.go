package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// runPublish builds the pushed commit on this Mac and uploads it as a draft
// release. Making the draft public stays a separate, manual step.
func runPublish(root string, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: publish")
	}
	if runtime.GOOS != "darwin" {
		return errors.New("publish requires macOS")
	}
	version, err := desktopVersion(root)
	if err != nil {
		return err
	}
	repository := os.Getenv("HEARTH_RELEASE_REPOSITORY")
	if repository == "" {
		repository = "JonZhang3/hearth"
	}
	commit, err := publishableCommit(root, repository, "v"+version)
	if err != nil {
		return err
	}
	if err := loadSigningEnvironment(root); err != nil {
		return err
	}
	out := filepath.Join(root, ".build", "release")
	var files, sums []string
	for _, arch := range macReleaseArchitectures {
		if err := runRelease(root, []string{arch}); err != nil {
			return err
		}
		target := "darwin-" + arch
		app := filepath.Join(out, target, "Hearth.app")
		for _, check := range [][]string{
			{"codesign", "--verify", "--deep", "--strict", app},
			{"spctl", "--assess", "--type", "execute", app},
			{"xcrun", "stapler", "validate", app},
		} {
			if err := command(root, check[0], check[1:]...).Run(); err != nil {
				return fmt.Errorf("verify %s: %w", check[0], err)
			}
		}
		// The next build replaces SHA256SUMS.
		named, lines, err := releaseFiles(out, target)
		if err != nil {
			return err
		}
		files, sums = append(files, named...), append(sums, lines...)
	}
	files, err = mergeReleaseFiles(out, files, sums)
	if err != nil {
		return err
	}
	// A release must match the commit it names, even after a long build.
	if err := requireUnchanged(root, commit); err != nil {
		return err
	}
	create := []string{"release", "create", "v" + version, "--repo", repository, "--draft", "--target", commit,
		"--title", "Hearth " + version, "--notes", "Source commit: " + commit}
	if err := command(root, "gh", create...).Run(); err != nil {
		return fmt.Errorf("create draft release: %w", err)
	}
	// Large parallel uploads time out, so send one file at a time.
	for _, file := range files {
		if err := uploadReleaseFile(root, repository, "v"+version, file); err != nil {
			return err
		}
	}
	fmt.Printf("Draft ready. Add the release notes, then run:\n  gh release edit v%s --repo %s --draft=false --latest\n", version, repository)
	return nil
}

// publishableCommit returns HEAD when it is clean, pushed to main, and its
// version has neither a tag nor a release.
func publishableCommit(root, repository, tag string) (string, error) {
	commit, err := output(root, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if err := requireUnchanged(root, commit); err != nil {
		return "", err
	}
	if err := command(root, "git", "fetch", "--quiet", "origin", "main").Run(); err != nil {
		return "", err
	}
	if err := command(root, "git", "merge-base", "--is-ancestor", commit, "FETCH_HEAD").Run(); err != nil {
		return "", errors.New("push this commit to main before publishing")
	}
	// The list includes drafts, which have no Git tag yet.
	tags, err := output(root, "gh", "release", "list", "--repo", repository, "--limit", "1000", "--json", "tagName", "--jq", ".[].tagName")
	if err != nil {
		return "", err
	}
	remote, err := output(root, "git", "ls-remote", "--tags", "origin", "refs/tags/"+tag)
	if err != nil {
		return "", err
	}
	for _, existing := range strings.Fields(tags) {
		if existing == tag {
			return "", fmt.Errorf("%s already has a release; update %s/VERSION or delete its draft", tag, desktopDir)
		}
	}
	if remote != "" {
		return "", fmt.Errorf("tag %s already exists; update %s/VERSION", tag, desktopDir)
	}
	return commit, nil
}

func requireUnchanged(root, commit string) error {
	head, err := output(root, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	changes, err := output(root, "git", "status", "--porcelain")
	if err != nil {
		return err
	}
	if head != commit || changes != "" {
		return errors.New("publish needs a clean checkout that stays on one commit")
	}
	return nil
}

var developerID = regexp.MustCompile(`"(Developer ID Application: [^"]+)"`)

// loadSigningEnvironment fills the signing settings that are not already set
// from this Mac. Keys stay in the release process and its children.
func loadSigningEnvironment(root string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	keys := filepath.Join(home, ".config", "hearth-native", "release", "update-keys")
	for name, file := range map[string]string{"HEARTH_UPDATE_PUBLIC_KEY": "mygo-update.pub", "MYGO_UPDATER_PRIVATE_KEY": "mygo-update.key"} {
		if os.Getenv(name) != "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(keys, file))
		if err != nil {
			return fmt.Errorf("set %s: %w", name, err)
		}
		if err := os.Setenv(name, strings.TrimSpace(string(data))); err != nil {
			return err
		}
	}
	if os.Getenv("HEARTH_SIGN_IDENTITY") == "" {
		identities, err := output(root, "security", "find-identity", "-v", "-p", "codesigning")
		if err != nil {
			return err
		}
		found := developerID.FindAllStringSubmatch(identities, -1)
		if len(found) != 1 {
			return fmt.Errorf("found %d valid Developer ID Application identities; set HEARTH_SIGN_IDENTITY", len(found))
		}
		if err := os.Setenv("HEARTH_SIGN_IDENTITY", found[0][1]); err != nil {
			return err
		}
	}
	profile := os.Getenv("HEARTH_NOTARY_PROFILE")
	if profile == "" {
		profile = "hearth-release"
		if err := os.Setenv("HEARTH_NOTARY_PROFILE", profile); err != nil {
			return err
		}
	}
	// Reject missing or revoked credentials before the long build.
	if _, err := output(root, "xcrun", "notarytool", "history", "--keychain-profile", profile); err != nil {
		return fmt.Errorf("notarization profile %q is unavailable; create it with xcrun notarytool store-credentials or set HEARTH_NOTARY_PROFILE: %w", profile, err)
	}
	return nil
}

func uploadReleaseFile(root, repository, tag, file string) error {
	var err error
	for attempt := range 5 {
		if attempt > 0 {
			time.Sleep(10 * time.Second)
		}
		if err = command(root, "gh", "release", "upload", tag, file, "--repo", repository, "--clobber").Run(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("upload %s to the draft: %w", filepath.Base(file), err)
}

// mergeReleaseFiles writes one SHA256SUMS for every architecture and lists
// each file once. Architectures may share a file only when its bytes match.
func mergeReleaseFiles(out string, files, sums []string) ([]string, error) {
	digests := map[string]string{}
	for _, line := range sums {
		digest, name, _ := strings.Cut(line, "  ")
		if previous, ok := digests[name]; ok && previous != digest {
			return nil, fmt.Errorf("architectures built different contents for %q", name)
		}
		digests[name] = digest
	}
	slices.Sort(sums)
	path := filepath.Join(out, "SHA256SUMS")
	if err := os.WriteFile(path, []byte(strings.Join(slices.Compact(sums), "\n")+"\n"), 0644); err != nil {
		return nil, err
	}
	merged, seen := []string{path}, map[string]bool{}
	for _, file := range files {
		if name := filepath.Base(file); !seen[name] {
			seen[name], merged = true, append(merged, file)
		}
	}
	return merged, nil
}

// releaseFiles lists the files named by MyGo for target and their SHA256SUMS
// lines after checking their digests.
func releaseFiles(out, target string) (files, sums []string, err error) {
	file, err := os.Open(filepath.Join(out, "SHA256SUMS"))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = file.Close() }()
	files = []string{filepath.Join(out, target, "update-"+target+".json")}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		digest, name, ok := strings.Cut(scanner.Text(), "  ")
		path := filepath.Join(out, target, name)
		if !ok || name != filepath.Base(name) || !verifiedFile(path, digest) {
			return nil, nil, fmt.Errorf("checksum mismatch for %q", name)
		}
		files, sums = append(files, path), append(sums, scanner.Text())
	}
	return files, sums, scanner.Err()
}

func output(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Stderr = dir, os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	return strings.TrimSpace(string(data)), nil
}
