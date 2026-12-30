package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestUpdate(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, _ := z.Create("Tonebench.exe")
	_, _ = f.Write([]byte("MZ new"))
	_ = z.Close()
	sum := sha256.Sum256(buf.Bytes())
	digest := hex.EncodeToString(sum[:])
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			_, _ = w.Write(buf.Bytes())
			return
		}
		rel := func(v string, pre bool, url, sum string) string {
			return fmt.Sprintf(`{"tag_name":"v%s","prerelease":%v,"body":"- Better\n\n`+"```"+`\nsums","assets":[{"name":"Tonebench-%s.zip","browser_download_url":"%s","digest":"sha256:%s"}]}`, v, pre, v, url, sum)
		}
		_, _ = fmt.Fprintf(w, "[%s,%s,%s,%s]", rel("9.0.0", false, "https://example.com/x.zip", digest), rel("2.1.0-beta.1", true, srv.URL+"/dl/b", digest),
			rel("2.0.0", false, srv.URL+"/dl/a", digest), `{"tag_name":"v3.0.0","assets":[]}`)
	}))
	defer srv.Close()
	oldURL, oldPrefix := releasesURL, downloadPrefix
	releasesURL, downloadPrefix = srv.URL, srv.URL+"/dl/"
	defer func() { releasesURL, downloadPrefix = oldURL, oldPrefix }()

	for current, want := range map[string]string{"2.0.0-beta.4": "2.1.0-beta.1", "1.5.1": "2.0.0", "2.0.0": "", "2.1.0-beta.1": ""} {
		u, err := findUpdate(current)
		if err != nil || (u == nil) != (want == "") || (u != nil && (u.Version != want || u.Notes != "- Better")) {
			t.Errorf("from %s: got %+v, %v", current, u, err)
		}
	}
	u, _ := findUpdate("1.5.1")
	if exe, err := u.download(); err != nil || string(exe) != "MZ new" {
		t.Errorf("download: %q, %v", exe, err)
	}
	u.sha256 = strings.Repeat("0", 64)
	if _, err := u.download(); err == nil {
		t.Error("took a file with the wrong checksum")
	}
}
