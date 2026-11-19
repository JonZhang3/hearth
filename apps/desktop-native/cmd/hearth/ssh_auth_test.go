package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestSSHTrustUsesHostFromTheFingerprintPrompt(t *testing.T) {
	fingerprint := "SHA256:Abc123"
	prompt := c.SSHPrompt{
		ConnectionProfileID: "destination",
		Message: "The authenticity of host '[jump.example]:2222 ([192.0.2.1]:2222)' can't be established.\n" +
			"ED25519 key fingerprint is SHA256:Abc123.\nAre you sure you want to continue connecting (yes/no/[fingerprint])?",
		Fingerprint: &fingerprint,
	}
	if host := sshTrustHostLabel(&prompt); host != "[jump.example]:2222 ([192.0.2.1]:2222)" {
		t.Fatalf("the dialog identified the wrong host: %q", host)
	}
	fingerprint = "SHA256:Other"
	if host := sshTrustHostLabel(&prompt); host != "" {
		t.Fatalf("the dialog associated another prompt's fingerprint with %q", host)
	}
}
