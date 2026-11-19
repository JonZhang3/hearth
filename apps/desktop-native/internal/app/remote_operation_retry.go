package app

import (
	"errors"
	"regexp"

	"github.com/JonZhang3/hearth/internal/contracts"
)

var remoteOperationCode = regexp.MustCompile(`\b([A-Z][A-Z0-9_]+):`)

// IsRemoteOperationOutcomeUnknown keeps the receipt when transport loss leaves
// a side effect unresolved. A known rejection permits a new attempt. Native RPC
// errors already carry the original runtimeError payload as RuntimeError.
func IsRemoteOperationOutcomeUnknown(reason error) bool {
	var code string
	var runtimeError *contracts.RuntimeError
	if errors.As(reason, &runtimeError) && runtimeError != nil {
		code = runtimeError.Code
	} else if reason != nil {
		if match := remoteOperationCode.FindStringSubmatch(reason.Error()); match != nil {
			code = match[1]
		}
	}
	return code == "" || code == "REMOTE_OUTCOME_UNKNOWN" || code == "SSH_CONNECTION_LOST" || code == "REMOTE_REQUEST_CANCELED"
}
