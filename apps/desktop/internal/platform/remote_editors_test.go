package platform

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// An editor must open the host the Worktree is on. A host from the SSH config
// goes by its name there, which carries its key, port and jump host; one whose
// settings a link would drop is not offered.
func TestRemoteEditorOpensTheWorktreesHost(t *testing.T) {
	alias, value := "devbox", "x"
	imported := c.SSHTargetFields{Source: "ssh-config", ConfigHost: &alias, Host: "10.0.0.8", Username: "dev", Port: 2222, IdentityFile: &value, ProxyJump: &value}
	manual := c.SSHTargetFields{Source: "manual", Host: "10.0.0.8", Username: "dev", Port: 22}
	other, keyed := manual, manual
	other.Port = 2222
	keyed.IdentityFile = &value
	for _, test := range []struct {
		editor string
		target c.SSHTargetFields
		file   bool
		want   string
	}{
		{"vscode", imported, true, "vscode://vscode-remote/ssh-remote+devbox/srv/a%20b.go:1:1"},
		{"zed", imported, true, "zed://ssh/devbox/srv/a%20b.go"},
		{"cursor", manual, false, "cursor://vscode-remote/ssh-remote+dev%4010.0.0.8/srv/a%20b.go?windowId=_blank"},
		{"zed", other, true, "zed://ssh/dev@10.0.0.8:2222/srv/a%20b.go"},
		{"vscode", other, true, ""},
		{"zed", keyed, true, ""},
	} {
		if got := RemoteEditorURL(test.editor, c.SSHTarget{SSHTargetFields: test.target}, "/srv/a b.go", test.file); got != test.want {
			t.Errorf("%s opens %q, want %q", test.editor, got, test.want)
		}
	}
}
