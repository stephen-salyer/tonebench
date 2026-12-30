package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MixApp is a program with its own volume, and its own preset if it has one. The
// rest of the sound goes through the main preset.
type MixApp struct {
	Exe    string `json:"exe"`
	Name   string `json:"name"`
	Volume int    `json:"volume"` // percent, 0 to 200
	Preset string `json:"preset"`
	Sound  *Sound `json:"sound,omitempty"` // edited by hand. Without this or a preset it follows the main sound
}

func (m MixApp) own() bool { return m.Preset != "" || m.Sound != nil }

// SoundApp is a program that has sound open, as reported by the mixer.
type SoundApp struct {
	Exe     string `json:"exe"`
	Name    string `json:"name"`
	Playing bool   `json:"playing"`
	Own     bool   `json:"own"`
	Failed  bool   `json:"failed"`
}

// cleanMix drops what has no effect.
func cleanMix(in []MixApp) []MixApp {
	out := []MixApp{}
	seen := map[string]bool{}
	for _, m := range in {
		m.Exe = strings.TrimSpace(m.Exe)
		key := strings.ToLower(m.Exe)
		if key == "" || seen[key] || strings.ContainsAny(m.Exe, "\t\r\n") {
			continue
		}
		seen[key] = true
		m.Volume = max(0, min(200, m.Volume))
		if m.Volume == 100 && !m.own() {
			continue
		}
		if m.Preset != "" {
			m.Sound = nil
		} else if m.Sound != nil {
			if m.Sound.Bands == nil {
				m.Sound.Bands = []Band{}
			}
			if len(m.Sound.Bands) > 16 {
				m.Sound.Bands = m.Sound.Bands[:16]
			}
		}
		out = append(out, m)
	}
	return out
}

// soundOf is a program's own sound, if it has one.
func soundOf(m MixApp, find func(string) (Preset, bool)) (Sound, bool) {
	if m.Sound != nil {
		return *m.Sound, true
	}
	if m.Preset != "" {
		if p, ok := find(m.Preset); ok {
			return p.Sound, true
		}
	}
	return Sound{}, false
}

func (a *App) mixIndex(exe string) int {
	return slices.IndexFunc(a.state.Mix, func(m MixApp) bool { return exe != "" && strings.EqualFold(m.Exe, exe) })
}

func (a *App) appSoundLocked(exe string) (Sound, bool) {
	if i := a.mixIndex(exe); i >= 0 {
		return soundOf(a.state.Mix[i], a.findPreset)
	}
	return Sound{}, false
}

// useLocked gives a program a preset. It is false if exe isn't in the mix.
func (a *App) useLocked(exe, preset string) bool {
	i := a.mixIndex(exe)
	if i < 0 {
		return false
	}
	a.state.Mix[i].Preset, a.state.Mix[i].Sound = preset, nil
	return true
}

func ownSound(mix []MixApp, exe string) bool {
	return slices.ContainsFunc(mix, func(m MixApp) bool { return m.own() && strings.EqualFold(m.Exe, exe) })
}

// chain writes a sound for the mixer: gains, then filters.
func chain(gainDB, balance float64, bands []Band, invert bool) string {
	left, right := 1.0, 1.0
	if balance > 0 {
		left = math.Max(1-balance, 0.001)
	} else {
		right = math.Max(1+balance, 0.001)
	}
	g := math.Pow(10, gainDB/20)
	left, right = left*g, right*g
	if invert {
		// A side that is almost off can't be brought back.
		left, right = 1/math.Max(left, 0.05), 1/math.Max(right, 0.05)
	}
	n := func(v float64) string { return " " + strconv.FormatFloat(v, 'g', -1, 64) }
	s := strings.TrimSpace(n(left) + n(right))
	for _, b := range bands {
		if !b.On || (invert && (b.Type == "HPQ" || b.Type == "LPQ")) { // a cut can't be undone
			continue
		}
		b.Freq, b.Q, b.Gain = clamp(b.Freq, 10, 22000), clamp(b.Q, 0.1, 20), clamp(b.Gain, -24, 24)
		b0, b1, b2, a0, a1, a2 := bandCoefs(b, 48000)
		if invert {
			b0, b1, b2, a0, a1, a2 = a0, a1, a2, b0, b1, b2
		}
		s += n(b0/a0) + n(b1/a0) + n(b2/a0) + n(a1/a0) + n(a2/a0)
	}
	return s
}

func soundPreamp(s Sound) float64 {
	if s.AutoPreamp {
		return clamp(autoPreamp(s), -30, 10)
	}
	return clamp(s.Preamp, -30, 10)
}

// deviceModes tells the mixer where the main preset is applied after it, so that it
// has to be undone first: 0 no, 1 yes, 2 yes, but further on, behind another
// program's device.
func deviceModes(devs []Device) map[string]int {
	realOn := slices.ContainsFunc(devs, func(d Device) bool { return !d.Virtual && d.Attached })
	out := map[string]int{}
	for _, d := range devs {
		switch {
		case d.Attached:
			out[d.ID] = 1
		case d.Virtual && realOn:
			out[d.ID] = 2
		default:
			out[d.ID] = 0
		}
	}
	return out
}

// keepsBack is true for the parts of a sound that can't be undone: the compressor and cuts.
func keepsBack(s Sound) bool {
	return s.Dyn.On || slices.ContainsFunc(s.Bands, func(b Band) bool { return b.On && (b.Type == "HPQ" || b.Type == "LPQ") })
}

// splitMain is true when the mixer has to apply those parts of the main preset, to one
// program at a time. In Equalizer APO they would also reach programs with their own sound.
func splitMain(st State, devs []Device) bool {
	return wantsSplit(st) && !slices.ContainsFunc(devs, func(d Device) bool { return d.Current && deviceModes(devs)[d.ID] != 1 })
}

func wantsSplit(st State) bool {
	return st.Enabled && keepsBack(st.Sound) && slices.ContainsFunc(st.Mix, MixApp.own)
}

// mixText is everything the mixer has to know. live says whether Equalizer APO uses
// the main preset at all. See mixer/mixer.cpp for the format.
func mixText(st State, find func(string) (Preset, bool), devs []Device, live bool) string {
	var sb strings.Builder
	sb.WriteString("begin\n")
	if st.Enabled {
		for id, m := range deviceModes(devs) {
			if !live {
				m = 0
			}
			fmt.Fprintf(&sb, "dev\t%s\t%d\n", id, m)
		}
		flat := chain(0, 0, nil, false)
		undo := chain(soundPreamp(st.Sound), st.Sound.Balance, st.Sound.Bands, true)
		apps, split := st.Mix, live && splitMain(st, devs)
		if split { // everything that is playing
			apps = append(slices.Clone(apps), MixApp{Exe: "*", Volume: 100})
		}
		for _, m := range apps {
			own, mine, back, dyn := 0, flat, flat, "-"
			if split {
				s := st.Sound
				if _, ok := soundOf(m, find); !ok {
					m.Sound = &s
				}
			}
			if m.Volume > 100 {
				own = 2 // needs the mixer to get louder, but keeps the main preset
			}
			if p, ok := soundOf(m, find); ok {
				own, back = 1, undo
				mine = chain(soundPreamp(p), p.Balance, p.Bands, false)
				if p.Dyn.On {
					dyn = dynText(p.Dyn)
				}
			}
			fmt.Fprintf(&sb, "app\t%s\t%s\t%d\t%s\t%s\t%s\n", m.Exe, strconv.FormatFloat(float64(m.Volume)/100, 'g', -1, 64), own, mine, back, dyn)
		}
	}
	sb.WriteString("end\n")
	return sb.String()
}

// mixLimits is true when those parts do reach programs with their own sound, because
// they are applied behind another program's device.
func mixLimits(st State, devs []Device) bool {
	return wantsSplit(st) && slices.ContainsFunc(devs, func(d Device) bool { return d.Current && deviceModes(devs)[d.ID] == 2 })
}

// Mixer runs the mixer process and keeps it up to date.
type Mixer struct {
	mu      sync.Mutex
	text    string
	needed  bool
	watched time.Time
	apps    []SoundApp
	wake    chan struct{}
	quit    chan struct{}
	done    chan struct{}
}

func newMixer() *Mixer {
	return &Mixer{wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
}

func (m *Mixer) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Mixer) set(text string, needed bool) {
	m.mu.Lock()
	changed := m.text != text || (needed && !m.needed)
	m.text = text
	m.needed = m.needed || needed // once in use, it stays until Tonebench closes
	m.mu.Unlock()
	if changed {
		m.poke()
	}
}

// watch returns the programs with sound, and keeps the list coming for a while.
func (m *Mixer) watch() []SoundApp {
	m.mu.Lock()
	first := time.Since(m.watched) > 4*time.Second
	m.watched = time.Now()
	m.needed = true
	m.mu.Unlock()
	if first {
		m.poke()
		time.Sleep(700 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.apps)
}

// close gives all programs their volume back.
func (m *Mixer) close() {
	close(m.quit)
	select {
	case <-m.done:
	case <-time.After(4 * time.Second):
	}
}

func (m *Mixer) run() {
	defer close(m.done)
	for wait := time.Second; ; {
		m.mu.Lock()
		needed := m.needed
		m.mu.Unlock()
		if !needed {
			select {
			case <-m.wake:
				continue
			case <-m.quit:
				return
			}
		}
		started := time.Now()
		quit, err := m.session()
		if quit {
			return
		}
		log.Println("mixer ended:", err)
		if time.Since(started) > time.Minute {
			wait = time.Second
		} else {
			wait = min(wait*2, time.Minute)
		}
		select {
		case <-m.quit:
			return
		case <-time.After(wait):
		}
	}
}

// session is one run of the mixer process.
func (m *Mixer) session() (quit bool, err error) {
	in, out, wait, err := startMixer()
	if err != nil {
		return false, err
	}
	ended := make(chan error, 1)
	go func() {
		r := bufio.NewReaderSize(out, 1<<16)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				ended <- wait()
				return
			}
			var msg struct {
				Apps []SoundApp `json:"apps"`
			}
			if json.Unmarshal(line, &msg) == nil {
				m.mu.Lock()
				m.apps = msg.Apps
				m.mu.Unlock()
			}
		}
	}()
	sent, watching := "", false
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		m.mu.Lock()
		text, watch := m.text, time.Since(m.watched) < 5*time.Second
		m.mu.Unlock()
		msg := ""
		if watch != watching {
			watching = watch
			msg = map[bool]string{true: "watch 1\n", false: "watch 0\n"}[watch]
		}
		if text != sent {
			sent = text
			msg += text
		}
		if msg != "" {
			if _, err := io.WriteString(in, msg); err != nil {
				log.Println("mixer:", err)
			}
		}
		select {
		case err := <-ended:
			return false, err
		case <-m.quit:
			_ = in.Close()
			select {
			case <-ended:
			case <-time.After(3 * time.Second):
			}
			return true, nil
		case <-m.wake:
		case <-tick.C:
		}
	}
}

// mixLocked passes the current state on to the mixer. Caller holds a.mu.
func (a *App) mixLocked() {
	if a.mix == nil || a.install {
		return
	}
	if len(a.state.Mix) > 0 {
		a.state.MixUsed = true
	}
	a.mix.set(mixText(a.state, a.findPreset, a.devices, a.apo.Found && a.apo.Link == linkOK), a.state.MixUsed)
}
