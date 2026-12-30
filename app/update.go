package main

import (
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

// Tonebench only says that there is a new version, and opens its page in the
// browser. It doesn't download or run one by itself: that is what malware does, and
// antivirus programs treat it as such.
var releasesURL = "https://api.github.com/repos/stephen-salyer/tonebench/releases?per_page=15"

const releasePage = "https://github.com/stephen-salyer/tonebench/releases/tag/v"

type Update struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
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
			Name string `json:"name"`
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
			if f.Name == "Tonebench-"+v+".zip" {
				notes, _, _ := strings.Cut(r.Body, "```")
				best = &Update{Version: v, Notes: strings.TrimSpace(notes)}
			}
		}
	}
	return best, nil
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

// openUpdate shows the new version's page in the user's own browser.
func (a *App) openUpdate() error {
	a.mu.Lock()
	u := a.update
	a.mu.Unlock()
	if u == nil {
		return errors.New("There is no newer version right now.")
	}
	return openInBrowser(releasePage + u.Version)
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
