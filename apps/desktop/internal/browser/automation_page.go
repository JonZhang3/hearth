package browser

import _ "embed"

// AutomationBootstrap installs the browser's document-scoped observers and refs.
// It runs in an isolated Chromium world.
//
//go:embed automation_page.js
var AutomationBootstrap string
