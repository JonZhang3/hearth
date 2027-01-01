// Package deployment holds what the app was built for. The packaging scripts set
// it from .env at the root of the repository, see environment.go in
// apps/desktop/scripts. It is empty in a program that was built without them.
package deployment

var (
	// SiteURL is the address of the website, without a slash at the end.
	SiteURL string
	// APIURL is the address of the backend service, without a slash at the end.
	APIURL string
	// RelayURL is the address of the relay (apps/relay) for remote control, without a
	// slash at the end. It is empty in a build without one.
	RelayURL string
	// PluginKey is the public key, as base64, that signs published plugins.
	PluginKey string
	// AppID is what the operating system knows this build by.
	AppID string
	// ReleaseRepository is the GitHub repository, as owner/name, that the update
	// feed reads.
	ReleaseRepository string
)
