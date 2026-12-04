package app

// BrowserCookiePolicy selects how local Browser tabs share website storage.
type BrowserCookiePolicy string

const (
	BrowserCookiesShared    BrowserCookiePolicy = "shared"
	BrowserCookiesUntilExit BrowserCookiePolicy = "until-exit"
	BrowserCookiesPerChat   BrowserCookiePolicy = "per-chat"
)

// Normalize defaults old preferences and unknown values to the shared profile.
func (p BrowserCookiePolicy) Normalize() BrowserCookiePolicy {
	switch p {
	case BrowserCookiesUntilExit, BrowserCookiesPerChat:
		return p
	default:
		return BrowserCookiesShared
	}
}
