package scope

import "testing"

func TestFromWindowsPath(t *testing.T) {
	tests := []struct {
		in   string
		want RootIdentity
		ok   bool
	}{
		{`\\wsl$\Ubuntu\home\me\app`, RootIdentity{RootWSL, "Ubuntu", "/home/me/app"}, true},
		{`\\wsl.localhost\Ubuntu\home\me\app`, RootIdentity{RootWSL, "Ubuntu", "/home/me/app"}, true},
		{`\\WSL.LOCALHOST\Debian\srv\.\x\..\app\`, RootIdentity{RootWSL, "Debian", "/srv/app"}, true},
		{`//wsl$/Ubuntu/home/me`, RootIdentity{RootWSL, "Ubuntu", "/home/me"}, true},
		{`\\wsl$\Ubuntu`, RootIdentity{RootWSL, "Ubuntu", "/"}, true},
		{`C:\Dev\troth`, RootIdentity{RootLocal, "", "c:/Dev/troth"}, true},
		{`c:/Dev/./troth/`, RootIdentity{RootLocal, "", "c:/Dev/troth"}, true},
		{`D:\`, RootIdentity{RootLocal, "", "d:/"}, true},
		{"/home/me/app", RootIdentity{RootLocal, "", "/home/me/app"}, true},
		{`\\wsl$`, RootIdentity{}, false},
		{`\\wsl$\`, RootIdentity{}, false},
		{`\\wsl.localhost\Ubuntu\..\..\x`, RootIdentity{}, false},
		{`\\server\share\dir`, RootIdentity{}, false},
		{`\\?\C:\x`, RootIdentity{}, false},
		{`C:dir`, RootIdentity{}, false},
		{`C:`, RootIdentity{}, false},
		{`C:\..\x`, RootIdentity{}, false},
		{`relative\dir`, RootIdentity{}, false},
		{`\rooted`, RootIdentity{}, false},
		{``, RootIdentity{}, false},
	}
	for _, tt := range tests {
		got, ok := FromWindowsPath(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("FromWindowsPath(%q) = %+v, %v", tt.in, got, ok)
		}
	}
}

func TestRootIdentityRoundTrip(t *testing.T) {
	roots := []RootIdentity{
		{RootLocal, "", "c:/dev/app"},
		{RootLocal, "", "/home/me"},
		{RootLocal, "", "d:/"},
		{RootWSL, "Ubuntu", "/home/me/app"},
		{RootWSL, "Ubuntu 24.04/x:y", "/"},
	}
	for _, r := range roots {
		s := r.String()
		got, ok := ParseRootIdentity(s)
		if !ok || got != r {
			t.Errorf("%q parsed as %+v, %v", s, got, ok)
		}
	}
}

func TestParseRootIdentityRefuses(t *testing.T) {
	for _, s := range []string{
		"", "local:", "local:C:/x", "local:c:\\x", "local:c:/x/", "local:c:/a/../b", "local:rel",
		"wsl://", "wsl:///x", "wsl://Ubuntu", "wsl://Ubuntu/a/", "wsl://Ubuntu/a/../b",
		"wsl://Ub%zz/x", "wsl://Ub%75ntu/x", "wsl:Ubuntu:/x", "other:/x",
	} {
		if got, ok := ParseRootIdentity(s); ok {
			t.Errorf("%q accepted as %+v", s, got)
		}
	}
}

func TestDistributionsStayDistinct(t *testing.T) {
	a, ok1 := FromWindowsPath(`\\wsl$\Ubuntu\home\me\app`)
	b, ok2 := FromWindowsPath(`\\wsl.localhost\Debian\home\me\app`)
	if !ok1 || !ok2 || a == b || a.String() == b.String() {
		t.Fatalf("a=%+v b=%+v", a, b)
	}
	// The two UNC prefixes name the same distribution.
	c, _ := FromWindowsPath(`\\wsl.localhost\Ubuntu\home\me\app`)
	if a != c || a.String() != c.String() {
		t.Errorf("a=%+v c=%+v", a, c)
	}
	// A local path with the same text is not a WSL root.
	l, _ := FromWindowsPath("/home/me/app")
	if l == a || l.String() == a.String() {
		t.Error("local and WSL roots collide")
	}
}
