package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// listServer answers every request with that list of releases.
func listServer(t *testing.T, status int, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "Troth/0.4.0" {
			t.Errorf("User-Agent %q", got)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestCheckForUpdate(t *testing.T) {
	cases := []struct {
		name, list, latest string
		newer              bool
	}{
		{"a newer pre-release", `[{"tag_name":"v0.5.0"},{"tag_name":"v0.4.0"}]`, "0.5.0", true},
		{"the newest is not the first", `[{"tag_name":"v0.4.1"},{"tag_name":"v0.10.0"}]`, "0.10.0", true},
		{"only this version and older", `[{"tag_name":"v0.4.0"},{"tag_name":"v0.3.0"}]`, "0.4.0", false},
		{"a draft does not count", `[{"tag_name":"v0.9.0","draft":true}]`, "0.4.0", false},
		{"a tag that is no version", `[{"tag_name":"nightly"}]`, "0.4.0", false},
		{"no releases", `[]`, "0.4.0", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checker := Checker{Current: "0.4.0", Source: listServer(t, http.StatusOK, c.list)}
			status, err := checker.CheckForUpdate(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if status.Latest != c.latest || status.Newer != c.newer || status.Page != ReleasesPage {
				t.Errorf("got %+v, want latest %s, newer %v", status, c.latest, c.newer)
			}
		})
	}
}

func TestCheckForUpdateSaysWhenItCannotAsk(t *testing.T) {
	for name, source := range map[string]string{
		"refused":  listServer(t, http.StatusForbidden, `{}`),
		"not JSON": listServer(t, http.StatusOK, `<html>`),
	} {
		if _, err := (Checker{Current: "0.4.0", Source: source}).CheckForUpdate(context.Background()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParse(t *testing.T) {
	for text, want := range map[string]version{"0.4.0": {0, 4, 0}, "v1.2.3": {1, 2, 3}, "v0.5.0-beta": {0, 5, 0}} {
		if got, ok := parse(text); !ok || got != want {
			t.Errorf("parse(%q) = %v, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "dev", "1.2", "1.2.x", "1.2.3.4"} {
		if _, ok := parse(text); ok {
			t.Errorf("parse(%q) succeeded", text)
		}
	}
}
