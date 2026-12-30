package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	order := []string{"1.5.1", "2.0.0-beta.4", "2.0.0-beta.10", "2.0.0", "2.0.1-beta.1", "2.0.1", "2.10.0"}
	for i, a := range order {
		for j, b := range order {
			if newer(a, b) != (i > j) {
				t.Errorf("newer(%s, %s) is wrong", a, b)
			}
		}
	}
	for _, v := range []string{"", "2.0", "2.0.0-rc.1", "2.0.0-beta.x", "latest"} {
		if newer(v, "1.0.0") {
			t.Errorf("%q shouldn't count as a version", v)
		}
	}
}

func TestFindUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := func(v string, pre bool) string {
			return fmt.Sprintf(`{"tag_name":"v%s","prerelease":%v,"body":"- Better\n\n`+"```"+`\nsums","assets":[{"name":"Tonebench-%s.zip"}]}`, v, pre, v)
		}
		_, _ = fmt.Fprintf(w, "[%s,%s,%s]", rel("2.1.0-beta.1", true), rel("2.0.0", false), `{"tag_name":"v3.0.0","assets":[]}`)
	}))
	defer srv.Close()
	old := releasesURL
	releasesURL = srv.URL
	defer func() { releasesURL = old }()
	for current, want := range map[string]string{"2.0.0-beta.4": "2.1.0-beta.1", "1.5.1": "2.0.0", "2.0.0": "", "2.1.0-beta.1": ""} {
		u, err := findUpdate(current)
		if err != nil || (u == nil) != (want == "") || (u != nil && (u.Version != want || u.Notes != "- Better")) {
			t.Errorf("from %s: got %+v, %v", current, u, err)
		}
	}
}
