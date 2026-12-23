package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// Tonebench writes its own file, Tonebench.txt, and adds a short marked block to
// Equalizer APO's config.txt that includes it. Everything else in config.txt
// belongs to the user (or to another program such as Peace) and is only ever
// replaced when they choose that, after a backup.

const includeFile = "Tonebench.txt"

const linkBlock = "# >>> Tonebench (added by Tonebench, removed when you uninstall it)\r\n" +
	"Device: all\r\nChannel: all\r\nInclude: " + includeFile + "\r\n# <<< Tonebench\r\n"

var linkRe = regexp.MustCompile(`(?ms)^# >>> Tonebench.*?^# <<< Tonebench[^\n]*(\n|\z)`)

type linkState string

const (
	linkOK    linkState = "ok"    // config.txt includes Tonebench
	linkFree  linkState = "free"  // nothing active in config.txt
	linkTaken linkState = "taken" // other settings there: ask first
)

func decodeText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		u := make([]uint16, (len(b)-2)/2)
		_ = binary.Read(bytes.NewReader(b[2:]), binary.LittleEndian, u)
		return string(utf16.Decode(u))
	}
	return strings.TrimPrefix(string(b), "\uFEFF")
}

// readUserConfig returns config.txt without anything Tonebench put there.
func readUserConfig(dir string) (rest string, linked bool, err error) {
	b, err := os.ReadFile(filepath.Join(dir, "config.txt"))
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	s := decodeText(b)
	if strings.HasPrefix(s, "# Written by Tonebench") { // versions before 2.0 owned the whole file
		return "", false, nil
	}
	return linkRe.ReplaceAllString(s, ""), linkRe.MatchString(s), nil
}

// Equalizer APO comes with this example. Nobody chose it, so it needn't be asked
// about, but it is still backed up.
var stockConfig = regexp.MustCompile(`^Preamp: -6 dB\s+Include: example\.txt\s+GraphicEQ:( \d+ 0;?)+$`)

func hasSettings(s string) bool {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			return true
		}
	}
	return false
}

func checkLink(dir string) linkState {
	rest, linked, err := readUserConfig(dir)
	switch {
	case linked:
		return linkOK
	case err == nil && stockConfig.MatchString(strings.TrimSpace(rest)):
		return linkFree
	case err != nil || hasSettings(rest):
		return linkTaken
	}
	return linkFree
}

// link adds the include block. With keep, the user's own settings stay in front.
func link(dir string, keep bool) error {
	rest, _, err := readUserConfig(dir)
	if err != nil {
		return err
	}
	cfg := filepath.Join(dir, "config.txt")
	if !keep && hasSettings(rest) {
		backup := filepath.Join(dir, "config.before-tonebench.txt")
		if _, err := os.Stat(backup); err == nil {
			backup = filepath.Join(dir, "config.before-tonebench-"+time.Now().Format("20060102-150405")+".txt")
		}
		if err := os.WriteFile(backup, []byte(rest), 0644); err != nil {
			return err
		}
		rest = ""
	}
	if rest != "" && !strings.HasSuffix(rest, "\n") {
		rest += "\r\n"
	}
	// Written in place: Equalizer APO watches the folder for changes.
	return os.WriteFile(cfg, []byte(rest+linkBlock), 0644)
}

// unlink takes Tonebench out of config.txt and puts back what it replaced.
func unlink(dir string) error {
	rest, _, err := readUserConfig(dir)
	if err != nil {
		return err
	}
	backup := ""
	if !hasSettings(rest) {
		var newest time.Time
		m, _ := filepath.Glob(filepath.Join(dir, "config.before-tonebench*.txt"))
		for _, p := range m {
			if st, err := os.Stat(p); err == nil && st.ModTime().After(newest) {
				newest, backup = st.ModTime(), p
			}
		}
		if backup != "" {
			b, err := os.ReadFile(backup)
			if err != nil {
				return err
			}
			rest = linkRe.ReplaceAllString(decodeText(b), "")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "config.txt"), []byte(rest), 0644); err != nil {
		return err
	}
	if backup != "" {
		_ = os.Remove(backup)
	}
	return nil
}
