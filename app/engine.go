package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

// Equalizer APO is a separate program (GPL 2.0). It isn't bundled: when someone
// clicks Install, its official installer is downloaded and must match this checksum.
const (
	engineVersion = "1.4.2"
	engineSize    = 11980366
	engineSHA256  = "7403be7427bbe1936a40dded082829b6e217fc4f5990fee5cba501f0ae055afa"
)

var engineURLs = []string{
	"https://downloads.sourceforge.net/project/equalizerapo/1.4.2/EqualizerAPO-x64-1.4.2.exe",
	"https://master.dl.sourceforge.net/project/equalizerapo/1.4.2/EqualizerAPO-x64-1.4.2.exe",
}

// setupError carries what went wrong from the admin helper to the app as an exit code.
type setupError int

const (
	errCancelled  setupError = 1
	errSetupOther setupError = 20 + iota - 1
	errDownload
	errChecksum
	errEngine
	errDevice
	errUnsupported
	// These two aren't failures: Tonebench is on for the device.
	needsRestart setupError = 10 // but the audio service wouldn't restart
	unconfirmed  setupError = 11 // but Windows didn't show that it runs
)

func (e setupError) Error() string {
	switch e {
	case errCancelled:
		return "Nothing was changed, because the Windows permission prompt was closed."
	case errDownload:
		return "Couldn't download Equalizer APO. Check your internet connection and try again."
	case errChecksum:
		return "The Equalizer APO download wasn't the expected file, so it wasn't installed. Try again later."
	case errEngine:
		return "Equalizer APO's installer didn't finish. Restart Windows and try again."
	case errDevice:
		return "Couldn't change that device. Open Devices at the bottom to try again, or pick another device there."
	case errUnsupported:
		return "Tonebench needs a PC with an Intel or AMD processor. This one has an ARM processor."
	}
	return "Setup didn't finish. Restart Windows and try again."
}

// exitCode turns a setup result into what the helper process returns.
func exitCode(err error) int {
	var s setupError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &s):
		return int(s)
	}
	return int(errSetupOther)
}

func downloadEngine(path string) error {
	client := &http.Client{Timeout: 5 * time.Minute}
	result := errDownload
	for _, url := range engineURLs {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Tonebench/"+appVersion)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		sum, err := saveChecked(resp, path)
		if err != nil {
			continue
		}
		if sum == engineSHA256 {
			return nil
		}
		_ = os.Remove(path)
		result = errChecksum
	}
	return result
}

func saveChecked(resp *http.Response, path string) (string, error) {
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, engineSize+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return hex.EncodeToString(h.Sum(nil)), err
}

// ---------- attaching Equalizer APO to a playback device ----------

// Device is the playback device Windows is using now.
type Device struct {
	ID       string `json:"id"` // {guid}
	Name     string `json:"name"`
	Attached bool   `json:"attached"`
	Current  bool   `json:"current"`
	Raw      bool   `json:"raw"`     // sound can be played around Equalizer APO
	Virtual  bool   `json:"virtual"` // made by a program, such as SteelSeries Sonar
}

// Ask is a question about devices for the window to show.
type Ask struct {
	Kind   string `json:"kind"`   // on, lost, choose or double
	Device Device `json:"device"` // what to turn on, or off for "double"
	From   string `json:"from"`   // the program's device that sound goes through first
}

// whatToAsk decides whether something about the devices needs attention.
//
// Programs for Razer, SteelSeries and other headsets often add a device of their
// own. Windows plays to that one, and the program sends the sound on to the real
// headphones. Tonebench belongs on the real ones: it then covers everything, and
// only once.
func whatToAsk(devs []Device, wasOn func(id string) bool) *Ask {
	var cur *Device
	var real []Device
	realOn := false
	for i, d := range devs {
		if d.Current {
			cur = &devs[i]
		} else if !d.Virtual {
			real = append(real, d)
			realOn = realOn || d.Attached
		}
	}
	switch {
	case cur == nil:
		return nil
	case !cur.Virtual || len(real) == 0:
		if cur.Attached {
			return nil
		}
		if wasOn(cur.ID) {
			return &Ask{Kind: "lost", Device: *cur}
		}
		return &Ask{Kind: "on", Device: *cur}
	case cur.Attached && realOn:
		return &Ask{Kind: "double", Device: *cur}
	case cur.Attached || realOn:
		return nil
	case len(real) == 1:
		return &Ask{Kind: "on", Device: real[0], From: cur.Name}
	}
	return &Ask{Kind: "choose", Device: *cur, From: cur.Name}
}

// looksVirtual tells a device made by software from real hardware. bus is how
// Windows found it.
func looksVirtual(bus, name string) bool {
	switch strings.ToUpper(bus) {
	case "ROOT", "SWD":
		return true
	}
	name = strings.ToLower(name)
	for _, n := range []string{"virtual", "sonar", "voicemeeter", "thx spatial"} {
		if strings.Contains(name, n) {
			return true
		}
	}
	return false
}

// Names Windows and Equalizer APO use in the registry.
const (
	apoPreMix  = "{EACD2258-FCAC-4FF4-B36D-419E924A6D79}"
	apoPostMix = "{EC1CC9CE-FAED-4822-828A-82A81A6F018F}"

	fxID        = "{d04e05a6-594b-4fb6-a80d-01af5eed7d1d},"
	fxLFX       = fxID + "1"
	fxGFX       = fxID + "2"
	fxSFX       = fxID + "5"
	fxMFX       = fxID + "6"
	fxEFX       = fxID + "7"
	fxModes     = "{d3993a3f-99c2-4402-b5ec-a92a0367664b}," // + the same number: which sounds it applies to
	fxTitle     = "{b725f130-47ef-101a-a5f1-02608c9eebac},10"
	fxDisabled  = "{1da5d803-d492-4edd-8c23-e0c0ffee7f0e},5" // "disable all enhancements"
	defaultMode = "{C18E2F7E-933D-4965-B7D1-1EEF228D2AF3}"
)

var fxSlots = []string{fxLFX, fxGFX, fxSFX, fxMFX, fxEFX}

// originalFx is what a device had before Equalizer APO, from that program's record.
func originalFx(fx, record map[string]string) (map[string]string, bool) {
	if !isAttached(fx) {
		return fx, true
	}
	out, exists := map[string]string{}, true
	for k, v := range fx {
		if !slices.Contains(fxSlots, k) {
			out[k] = v
		}
	}
	for _, k := range fxSlots {
		switch v := record[k]; v {
		case "", "!VALUE":
		case "!KEY":
			exists = false
		default:
			out[k] = v
		}
	}
	if !exists {
		return map[string]string{}, false
	}
	return out, true
}

func isAttached(fx map[string]string) bool {
	for _, s := range fxSlots {
		if strings.EqualFold(fx[s], apoPreMix) || strings.EqualFold(fx[s], apoPostMix) {
			return true
		}
	}
	return false
}

// attachPlan is what to write so that Equalizer APO runs on a device. It records
// the driver's own effects the way Equalizer APO's Device Selector does, so they
// keep working and that program can manage or undo it later.
type attachPlan struct {
	Child  map[string]string // Equalizer APO's record for this device
	Set    map[string]string // device effect settings
	Modes  []string          // device settings that need the default mode, if missing
	Delete []string
}

// attachMode is the pair of effect stages to use. Which ones Windows really runs
// depends on the device and the Windows version, so attaching tries them in turn.
type attachMode int

const (
	modeSFXEFX attachMode = iota
	modeSFXMFX
	modeLFXGFX
)

// modesToTry starts with the one most likely to work for this device. exists is
// false if it has no effect settings; combined is how Windows 11 shows some
// Bluetooth headphones.
func modesToTry(fx map[string]string, exists, combined bool) []attachMode {
	old := fx[fxLFX] != "" || fx[fxGFX] != ""
	newer := false
	for name := range fx {
		if strings.HasPrefix(name, fxID) && name != fxLFX && name != fxGFX {
			switch strings.TrimPrefix(name, fxID) {
			case "5", "6", "7", "13", "14", "15":
				newer = true
			}
		}
	}
	switch {
	case !exists || (old && !newer): // the driver only knows the older kind
		return []attachMode{modeLFXGFX, modeSFXEFX, modeSFXMFX}
	case combined: // the last stage never runs on these
		return []attachMode{modeSFXMFX, modeSFXEFX, modeLFXGFX}
	}
	return []attachMode{modeSFXEFX, modeSFXMFX, modeLFXGFX}
}

// planAttach takes the device's own effect settings, from before Equalizer APO.
func planAttach(fx map[string]string, exists bool, mode attachMode) attachPlan {
	pre, post, altPre, altPost := fxSFX, fxEFX, fxLFX, fxGFX
	switch mode {
	case modeSFXMFX:
		post = fxMFX
	case modeLFXGFX:
		pre, post, altPre, altPost = fxLFX, fxGFX, fxSFX, fxMFX
	}

	p := attachPlan{Child: map[string]string{}, Set: map[string]string{pre: apoPreMix, post: apoPostMix}}
	for _, s := range fxSlots {
		switch {
		case !exists:
			p.Child[s] = "!KEY"
		case fx[s] == "":
			p.Child[s] = "!VALUE"
		default:
			p.Child[s] = fx[s]
		}
	}
	childPre, childPost := fx[pre], fx[post]
	if childPre == "" && childPost == "" {
		childPre, childPost = fx[altPre], fx[altPost]
	}
	p.Child["PreMixChild"], p.Child["PostMixChild"] = childPre, childPost
	p.Child["AllowSilentBufferModification"] = "false"
	p.Child["Version"] = "2"
	if !exists {
		p.Set[fxTitle] = "Equalizer APO"
	}
	drop := []string{fxLFX, fxGFX}
	if pre == fxLFX {
		drop = []string{fxSFX, fxMFX, fxEFX}
	} else {
		p.Modes = []string{fxModes + strings.TrimPrefix(pre, fxID), fxModes + strings.TrimPrefix(post, fxID)}
	}
	for _, s := range drop {
		if fx[s] != "" {
			p.Delete = append(p.Delete, s)
		}
	}
	if _, ok := fx[fxDisabled]; ok {
		p.Delete = append(p.Delete, fxDisabled)
	}
	return p
}
