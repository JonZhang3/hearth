package runtime

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// providerVersions lists what an installation needs. Below minimum a Chat cannot
// work or loses data; below full it works without some features. Providers and
// limits without an entry had no failing version when checked.
var providerVersions = map[string]struct{ minimum, full string }{
	// Before 0.145.0 thread/fork ignores beforeTurnId, so an edited message would
	// keep the replies it replaces. Before 0.141.0 thread/start rejects the tools.
	"codex": {minimum: "0.145.0"},
	// Before 2.1.197 models have no IDs. See startClaudeProcess for 2.1.334.
	"claude": {minimum: "2.1.197", full: "2.1.334"},
	// Pi reports agent_settled since 0.80.4.
	"pi": {full: "0.80.4"},
	// Before 1.5.28 session/fork copies the whole session, so an edited message
	// would keep the replies it replaces.
	"antigravity": {minimum: "1.5.28"},
	// The oldest version Hearth was tested with. The CLI updates itself.
	"grok": {minimum: "1.0.116"},
}

// checkProviderVersion records in snapshot which version its CLI should have,
// and reports whether a Chat can use the installed one. An unknown version can,
// and so can a CLI built from source, which calls itself 0.0.0.
func checkProviderVersion(snapshot *c.ProviderSnapshot) bool {
	need := providerVersions[snapshot.Kind]
	if snapshot.Kind == "opencode" && openCodeVersion2(snapshot.Version) {
		need.minimum = openCode2Minimum
	}
	installed := NormalizeProviderMaintenanceVersion(snapshot.Version)
	older := func(version string) bool {
		return version != "" && installed != nil && *installed != "0.0.0" && compareMaintenanceVersions(*installed, version) < 0
	}
	switch {
	case older(need.minimum):
		snapshot.Status, snapshot.NeededVersion = "incompatible", &need.minimum
		return false
	case older(need.full):
		snapshot.NeededVersion = &need.full
	}
	return true
}

// versionAtLeast compares what a CLI printed as its version, which may also name
// the CLI. An unknown version is not enough.
func versionAtLeast(printed *string, version string) bool {
	installed := NormalizeProviderMaintenanceVersion(printed)
	return installed != nil && compareMaintenanceVersions(*installed, version) >= 0
}
