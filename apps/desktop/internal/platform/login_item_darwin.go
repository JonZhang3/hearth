package platform

import "github.com/ebitengine/purego/objc"

// LoginItemAwaitsApproval reports that macOS lists the app as a login item but
// does not start it, because its switch for background activity is off in
// System Settings. Call on the App main thread.
func LoginItemAwaitsApproval() bool {
	const requiresApproval = 2 // SMAppServiceStatusRequiresApproval
	class := objc.GetClass("SMAppService")
	if class == 0 {
		return false // Before macOS 13.
	}
	service := objc.ID(class).Send(objc.RegisterName("mainAppService"))
	return objc.Send[int](service, objc.RegisterName("status")) == requiresApproval
}
