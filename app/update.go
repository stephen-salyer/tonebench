package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Updates come from this project's own releases on GitHub, and nowhere else.
var (
	releasesURL    = "https://api.github.com/repos/stephen-salyer/tonebench/releases?per_page=15"
	downloadPrefix = "https://github.com/stephen-salyer/tonebench/releases/download/"
)

const maxUpdate = 64 << 20

type Update struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	url     string
	sha256  string
}

// newer compares versions such as 2.0.0-beta.4 and 2.0.0.
func newer(a, b string) bool {
	parse := func(v string) (n [4]int, ok bool) {
		main, beta, isBeta := strings.Cut(strings.TrimPrefix(v, "v"), "-beta.")
		parts := strings.Split(main, ".")
		if len(parts) != 3 {
			return n, false
		}
		for i, p := range append(parts, beta) {
			if i == 3 && !isBeta {
				n[3] = 1 << 30 // the finished version comes after all its betas
				break
			}
			x, err := strconv.Atoi(p)
			if err != nil || x < 0 {
				return n, false
			}
			n[i] = x
		}
		return n, true
	}
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// findUpdate asks GitHub for a version newer than current. Betas are only offered
// to people who are on one.
func findUpdate(current string) (*Update, error) {
	req, err := http.NewRequest("GET", releasesURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", appName)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var releases []struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return nil, err
	}
	var best *Update
	for _, r := range releases {
		v := strings.TrimPrefix(r.Tag, "v")
		if r.Draft || (r.Prerelease && !strings.Contains(current, "-")) || !newer(v, current) || (best != nil && !newer(v, best.Version)) {
			continue
		}
		for _, f := range r.Assets { // none yet means GitHub is still building it
			sum, ok := strings.CutPrefix(f.Digest, "sha256:")
			if f.Name == "Tonebench-"+v+".zip" && ok && len(sum) == 64 && strings.HasPrefix(f.URL, downloadPrefix) {
				notes, _, _ := strings.Cut(r.Body, "```")
				best = &Update{Version: v, Notes: strings.TrimSpace(notes), url: f.URL, sha256: strings.ToLower(sum)}
			}
		}
	}
	return best, nil
}

// download returns the new Tonebench.exe, after checking that it is the file that
// GitHub lists for this release.
func (u *Update) download() ([]byte, error) {
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Get(u.url)
	if err != nil {
		return nil, errors.New("Couldn't download the update. Check your internet connection and try again.")
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdate+1))
	if err != nil || resp.StatusCode != 200 || len(b) > maxUpdate {
		return nil, errors.New("Couldn't download the update. Check your internet connection and try again.")
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != u.sha256 {
		return nil, errors.New("The download isn't the file that was published, so it wasn't installed. Try again later.")
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("The update can't be opened.")
	}
	f, err := z.Open("Tonebench.exe")
	if err != nil {
		return nil, errors.New("The update has no Tonebench.exe in it.")
	}
	defer f.Close()
	exe, err := io.ReadAll(io.LimitReader(f, maxUpdate+1))
	if err != nil || len(exe) > maxUpdate || !bytes.HasPrefix(exe, []byte("MZ")) {
		return nil, errors.New("The update can't be opened.")
	}
	return exe, nil
}

func (a *App) checkUpdate() error {
	u, err := findUpdate(appVersion)
	if err != nil {
		log.Println("update check:", err)
		return errors.New("Couldn't reach GitHub to look for updates. Try again later.")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if (u == nil) != (a.update == nil) || (u != nil && u.Version != a.update.Version) {
		a.version++
	}
	a.update = u
	return nil
}

// installUpdate starts the new version, which replaces this one and carries on.
func (a *App) installUpdate() error {
	a.mu.Lock()
	u, busy := a.update, a.busy
	if u == nil || busy || a.install {
		a.mu.Unlock()
		return errors.New("There is no update to install right now.")
	}
	a.busy = true
	a.mu.Unlock()
	exe, err := u.download()
	if err == nil {
		err = runUpdate(exe)
	}
	a.mu.Lock()
	a.busy = false
	a.mu.Unlock()
	log.Printf("update to %s: %v", u.Version, err)
	return err
}

// watchUpdates looks once a day, unless that is turned off.
func (a *App) watchUpdates() {
	time.Sleep(20 * time.Second)
	for {
		a.mu.Lock()
		look := !a.state.NoUpdateCheck && !a.install
		a.mu.Unlock()
		if look {
			_ = a.checkUpdate()
		}
		time.Sleep(24 * time.Hour)
	}
}
