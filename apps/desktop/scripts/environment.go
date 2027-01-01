package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// deployment is what a build belongs to. .env.example describes each value.
type deployment struct {
	siteURL, apiURL, relayURL, pluginKey, appID, repository string
}

var (
	appIDPattern      = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)
)

// loadEnvironment adds the variables of .env, if there is one, to the environment
// of this process and the builds it starts. A variable that has a value keeps it;
// an empty one counts as missing, as GitHub Actions passes unset variables that way.
func loadEnvironment(root string) error {
	data, err := os.ReadFile(filepath.Join(root, ".env"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return errors.New(".env: a line is not in the form NAME=value")
		}
		if os.Getenv(key) != "" {
			continue
		}
		if err := os.Setenv(key, strings.Trim(strings.TrimSpace(value), `"'`)); err != nil {
			return err
		}
	}
	return nil
}

// readDeployment reads and checks the values that loadEnvironment provided. A
// development build can do without the addresses and the plugin key. The checks also
// keep spaces out of the values, which would split the linker flags.
func readDeployment(development bool) (deployment, error) {
	d := deployment{
		siteURL: os.Getenv("HEARTH_SITE_URL"), apiURL: os.Getenv("HEARTH_API_URL"), relayURL: os.Getenv("HEARTH_RELAY_URL"), pluginKey: os.Getenv("HEARTH_PLUGIN_KEY"),
		appID: os.Getenv("HEARTH_APP_ID"), repository: os.Getenv("HEARTH_RELEASE_REPOSITORY"),
	}
	if d.appID == "" || d.repository == "" {
		return d, errors.New("HEARTH_APP_ID and HEARTH_RELEASE_REPOSITORY are not set: copy .env.example to .env")
	}
	for name, value := range map[string]string{"HEARTH_SITE_URL": d.siteURL, "HEARTH_API_URL": d.apiURL, "HEARTH_RELAY_URL": d.relayURL} {
		if (development || name == "HEARTH_RELAY_URL") && value == "" {
			continue
		}
		if address, err := url.Parse(value); err != nil || address.Host == "" || value != "https://"+address.Host {
			return d, fmt.Errorf("%s must be an address such as https://example.com, without a path", name)
		}
	}
	if key, err := base64.StdEncoding.DecodeString(d.pluginKey); (err != nil || len(key) != ed25519.PublicKeySize) && (!development || d.pluginKey != "") {
		return d, errors.New("HEARTH_PLUGIN_KEY must be the content of plugin-catalog.pub")
	}
	if !appIDPattern.MatchString(d.appID) {
		return d, errors.New("HEARTH_APP_ID must be a reverse domain name such as com.example.hearth")
	}
	if !repositoryPattern.MatchString(d.repository) || strings.HasSuffix(d.repository, "/.") || strings.HasSuffix(d.repository, "/..") {
		return d, errors.New("HEARTH_RELEASE_REPOSITORY must be a GitHub owner/repository")
	}
	return d, nil
}

// ldflags returns the linker flags that build the values into a program.
func (d deployment) ldflags() string {
	const variable = "-X github.com/JonZhang3/hearth/internal/deployment."
	return strings.Join([]string{
		variable + "SiteURL=" + d.siteURL,
		variable + "APIURL=" + d.apiURL,
		variable + "RelayURL=" + d.relayURL,
		variable + "PluginKey=" + d.pluginKey,
		variable + "AppID=" + d.appID,
		variable + "ReleaseRepository=" + d.repository,
	}, " ")
}
