package contracts

import "testing"

func TestHostPaths(t *testing.T) {
	for p, want := range map[string]string{
		`C:\Users\jon\Desktop\hearth`:  "hearth",
		`C:\Users\jon\Desktop\hearth\`: "hearth",
		`C:/Users/jon/x`:               "x",
		`C:\`:                          "C:",
		`\\server\share\x`:             "x",
		"/home/jo/x/":                  "x",
	} {
		if got := HostPathName(p); got != want {
			t.Errorf("HostPathName(%q) = %q, want %q", p, got, want)
		}
	}
	for _, test := range [][3]string{
		{`C:\Users\jon`, "src/a.go", `C:\Users\jon\src\a.go`},
		{`C:\`, "new", `C:\new`},
		{"/home/jo", "src/a.go", "/home/jo/src/a.go"},
		{"/", "new", "/new"},
		{"~", "new", "~/new"},
		{"/home/jo", "", "/home/jo"},
	} {
		if got := JoinHostPath(test[0], test[1]); got != test[2] {
			t.Errorf("JoinHostPath(%q, %q) = %q, want %q", test[0], test[1], got, test[2])
		}
	}
	for _, test := range [][3]string{
		{`C:\Users\jon`, `c:\users\jon\src\a.go`, "src/a.go"},
		{`C:\Users\jon`, "C:/Users/jon/a.go", "a.go"},
		{`C:\Users\jon`, `C:\Users\jonas\a.go`, ""},
		{"/home/jo", "/home/jo/a.go", "a.go"},
		{"/home/jo", "/home/JO/a.go", ""},
		{"/home/jo", "/home/jo", ""},
	} {
		got, inside := RelativeHostPath(test[0], test[1])
		if got != test[2] || inside != (test[2] != "") {
			t.Errorf("RelativeHostPath(%q, %q) = %q, %v, want %q", test[0], test[1], got, inside, test[2])
		}
	}
}
