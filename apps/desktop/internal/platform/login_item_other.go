//go:build !darwin

package platform

// LoginItemAwaitsApproval is false, as only macOS asks for an approval.
func LoginItemAwaitsApproval() bool { return false }
