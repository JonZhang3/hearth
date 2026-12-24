package browser

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// GlobalProfileVersion is the fallback reset version for every managed browser profile.
const GlobalProfileVersion = "all"

const profileVersionsFile = ".profile-versions.json"

var profileBasePattern = regexp.MustCompile(`^(default|(?:chat|ssh)-[0-9a-f]{64})$`)
var profileVersionPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ReadProfileVersions restores the active storage version of each cleared profile.
func ReadProfileVersions(root string) (map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(root, profileVersionsFile))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	versions := map[string]string{}
	if err := json.Unmarshal(raw, &versions); err != nil {
		return nil, err
	}
	if err := validateProfileVersions(versions); err != nil {
		return nil, err
	}
	if versions == nil {
		versions = map[string]string{}
	}
	return versions, nil
}

// WriteProfileVersions commits a reset before any guest starts using the new profile.
func WriteProfileVersions(root string, versions map[string]string) error {
	if !filepath.IsAbs(root) {
		return errors.New("browser profile directory is unavailable")
	}
	if err := validateProfileVersions(versions); err != nil {
		return err
	}
	data, err := json.Marshal(versions)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, ".profile-versions-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(root, profileVersionsFile))
}

// ProfileVersion returns the latest reset for a shared or per-Chat profile.
func ProfileVersion(versions map[string]string, base string) string {
	if version := versions[base]; version != "" {
		return version
	}
	if profileBasePattern.MatchString(base) {
		return versions[GlobalProfileVersion]
	}
	return ""
}

func validateProfileVersions(versions map[string]string) error {
	for base, version := range versions {
		if (base != GlobalProfileVersion && !profileBasePattern.MatchString(base)) || !profileVersionPattern.MatchString(version) {
			return errors.New("invalid browser profile version")
		}
	}
	return nil
}

// PurgeRetiredProfiles removes old profile directories while CEF is stopped.
// Retired names are never handed back to CEF as a tab's request context.
func PurgeRetiredProfiles(root string, versions map[string]string) error {
	if len(versions) == 0 {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var purgeErr error
	for _, entry := range entries {
		name := entry.Name()
		base, version := name, ""
		if before, after, ok := strings.Cut(name, "-reset-"); ok {
			base, version = before, after
			if !profileVersionPattern.MatchString(version) {
				continue
			}
		}
		if active := ProfileVersion(versions, base); active != "" && active != version {
			purgeErr = errors.Join(purgeErr, os.RemoveAll(filepath.Join(root, name)))
		}
	}
	return purgeErr
}
