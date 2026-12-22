package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The running Tonebench writes its access key and address to a file only this
// Windows user has, so each user on a PC can run their own copy.

func writeSession(dataDir, token, addr string) error {
	return os.WriteFile(filepath.Join(dataDir, "session"), []byte(token+" "+addr), 0600)
}

func readSession(dataDir string) (token, addr string) {
	b, _ := os.ReadFile(filepath.Join(dataDir, "session"))
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return "", ""
	}
	if len(f) == 1 {
		return f[0], listenAddr // versions before 2.0 always used this one
	}
	return f[0], f[1]
}

// callRunning asks this user's running Tonebench to do something. False means
// there isn't one (or it is too old to know the request).
func callRunning(dataDir, path string) bool {
	token, addr := readSession(dataDir)
	if token == "" {
		return false
	}
	req, err := http.NewRequest("POST", "http://"+addr+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Token", token)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func waitStopped(dataDir string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if !callRunning(dataDir, "/api/ping") {
			return true
		}
	}
	return false
}
