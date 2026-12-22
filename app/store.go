package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// Settings and presets are plain JSON files. A file that can't be understood is
// never overwritten: it is set aside, and the last good copy (.bak) is used.

// loadJSON reads path into v. It returns a message for the user when something
// was wrong, and ok=false when the file exists but must not be replaced.
func loadJSON(path string, v any) (notice string, ok bool) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", true
	}
	name := filepath.Base(path)
	if err != nil {
		return fmt.Sprintf("Couldn't read %s, so changes won't be saved this time: %v", name, err), false
	}
	if json.Unmarshal(b, v) == nil {
		_ = os.WriteFile(path+".bak", b, 0644)
		return "", true
	}
	aside := path + ".damaged-" + time.Now().Format("20060102-150405")
	if err := os.Rename(path, aside); err != nil {
		return fmt.Sprintf("%s is damaged, so changes won't be saved this time", name), false
	}
	log.Println("damaged file set aside:", aside)
	if b, err := os.ReadFile(path + ".bak"); err == nil && json.Unmarshal(b, v) == nil {
		return fmt.Sprintf("%s was damaged. Tonebench went back to the last good copy and kept the damaged file as %s.", name, filepath.Base(aside)), true
	}
	return fmt.Sprintf("%s was damaged and there was no good copy to go back to. It was kept as %s.", name, filepath.Base(aside)), true
}

// saveJSON replaces path in one step, so a crash can't leave half a file.
func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// Antivirus programs can hold a file open for a moment.
	for i := 0; ; i++ {
		if err = os.Rename(tmp, path); err == nil || i == 4 {
			return err
		}
		time.Sleep(40 * time.Millisecond)
	}
}
