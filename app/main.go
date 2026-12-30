// Tonebench - a modern front end for Equalizer APO.
// It serves a local UI, writes a config file that Equalizer APO includes, and
// ships a small compressor/limiter plugin that Equalizer APO loads.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const appName = "Tonebench"

// Preferred address. Another user on the same PC may have it; then any free port is used.
const listenAddr = "127.0.0.1:47811"

// setupRev goes up when the admin setup step does something new.
const setupRev = 2

//go:embed VERSION
var versionFile string
var appVersion = strings.TrimSpace(versionFile)

//go:embed web
var webFS embed.FS

//go:embed assets/TonebenchDynamics.dll
var pluginDLL []byte

// ---------- data model ----------

type Band struct {
	On   bool    `json:"on"`
	Type string  `json:"type"` // PK, LSC, HSC, HPQ, LPQ
	Freq float64 `json:"freq"`
	Gain float64 `json:"gain"`
	Q    float64 `json:"q"`
}

type Dynamics struct {
	On      bool    `json:"on"`
	Thr     float64 `json:"thr"`
	Ratio   float64 `json:"ratio"`
	Att     float64 `json:"att"`
	Rel     float64 `json:"rel"`
	Knee    float64 `json:"knee"`
	Makeup  float64 `json:"makeup"`
	Ceil    float64 `json:"ceil"`
	Limiter bool    `json:"limiter"`
}

type Sound struct {
	Preamp     float64  `json:"preamp"`
	AutoPreamp bool     `json:"autoPreamp"`
	Balance    float64  `json:"balance"` // -1 (left) .. 1 (right)
	Bands      []Band   `json:"bands"`
	Dyn        Dynamics `json:"dyn"`
}

type Preset struct {
	Name    string `json:"name"`
	BuiltIn bool   `json:"builtIn"`
	Desc    string `json:"desc"`
	Sound   Sound  `json:"sound"`
}

// Rule: when a program matching Exe (or, if the exe can't be read, a window
// title containing Name) is in front, switch to Preset.
type Rule struct {
	Exe    string `json:"exe"`
	Name   string `json:"name"`
	Preset string `json:"preset"`
}

type State struct {
	Enabled       bool     `json:"enabled"`
	Active        string   `json:"active"` // preset name last applied ("" = custom)
	Sound         Sound    `json:"sound"`
	Hotkeys       []string `json:"hotkeys"` // preset names for Ctrl+Alt+1..9
	AutoSwitch    bool     `json:"autoSwitch"`
	Rules         []Rule   `json:"rules"`
	Fallback      string   `json:"fallback"` // preset when no rule matches; "" = leave as is
	Theme         string   `json:"theme"`    // color choice: forest (also ""), midnight, ember
	Initialized   bool     `json:"initialized"`
	Welcomed      bool     `json:"welcomed"`      // first-run questions answered
	SetupRev      int      `json:"setupRev"`      // last admin setup that finished
	OwnEngine     bool     `json:"ownEngine"`     // Tonebench installed Equalizer APO
	SkipDevices   []string `json:"skipDevices"`   // devices the user said "not now" to, or turned off
	OnDevices     []string `json:"onDevices"`     // devices Tonebench has been on for
	Recheck       *Recheck `json:"recheck"`       // a device where it may need a restart
	Mix           []MixApp `json:"mix"`           // programs with their own volume or preset
	MixUsed       bool     `json:"mixUsed"`       // the mixer has been in use, and may have volumes to give back
	NoUpdateCheck bool     `json:"noUpdateCheck"` // don't look for updates by itself
	Schema        int      `json:"schema"`
}

// Recheck remembers that Windows may need a restart before a device works. It goes
// away by itself after one, so nobody is asked twice.
type Recheck struct {
	Device string `json:"device"`
	Failed bool   `json:"failed"` // the audio service wouldn't restart
	Boot   int64  `json:"boot"`
}

func defaultRules() []Rule {
	return []Rule{
		{Exe: "League of Legends.exe", Name: "League of Legends", Preset: "League of Legends"},
		{Exe: "Overwatch.exe", Name: "Overwatch", Preset: "Overwatch"},
		{Exe: "Discord.exe", Name: "Discord", Preset: "Discord"},
	}
}

type App struct {
	mu        sync.Mutex
	state     State
	user      []Preset
	version   int64 // bumps on every change, UI polls it
	dataDir   string
	apo       APOInfo
	device    Device   // the one playing now
	devices   []Device // all that are on
	mix       *Mixer
	update    *Update // a newer version, if there is one
	install   bool    // running from a download, not installed yet
	busy      bool    // setup is running
	lastPing  time.Time
	window    string // id of the one page allowed to be open; the newest wins
	lastError string // last action that failed
	saveError string
	notice    string          // something the user should know about startup
	noSave    map[string]bool // files that must not be overwritten
	// auto-switch
	autoReason string // shown in the UI, e.g. "Overwatch is in front"
	lastFgKey  string
	onChange   func() // platform hook (tray tooltip)
}

type APOInfo struct {
	Found      bool   `json:"found"`
	InstallDir string `json:"installDir"`
	ConfigDir  string `json:"configDir"`
	Writable   bool   `json:"writable"`
	PluginOK   bool   `json:"pluginOK"`
	// PluginOpen: the plugin folder is writable without admin (set by v1.0/1.1 setup).
	// The audio service loads code from there, so setup should be run again to lock it.
	PluginOpen bool      `json:"pluginOpen"`
	PluginPath string    `json:"pluginPath"` // installed copy matching this build, if any
	Link       linkState `json:"link"`
	Old        bool      `json:"old"` // too old to check that it runs; setup updates it
}

func defaultDynamics() Dynamics {
	return Dynamics{On: false, Thr: -18, Ratio: 3, Att: 10, Rel: 150, Knee: 6, Makeup: 4, Ceil: -1, Limiter: true}
}

func builtinPresets() []Preset {
	dyn := defaultDynamics()
	fps := dyn
	fps.On, fps.Thr, fps.Ratio, fps.Att, fps.Rel, fps.Makeup = true, -26, 3, 5, 120, 7
	night := dyn
	night.On, night.Thr, night.Ratio, night.Att, night.Rel, night.Makeup = true, -32, 6, 3, 250, 12
	voice := dyn
	voice.On, voice.Thr, voice.Ratio, voice.Makeup = true, -22, 2.5, 4
	lol := dyn
	lol.On, lol.Thr, lol.Ratio, lol.Att, lol.Rel, lol.Makeup = true, -22, 2, 8, 150, 3
	ow := dyn
	ow.On, ow.Thr, ow.Ratio, ow.Att, ow.Rel, ow.Makeup = true, -24, 3, 5, 120, 6
	disc := dyn
	disc.On, disc.Thr, disc.Ratio, disc.Att, disc.Rel, disc.Makeup = true, -26, 3, 5, 200, 6
	return []Preset{
		{Name: "Flat", BuiltIn: true, Desc: "No processing. Your headphones as they are.",
			Sound: Sound{AutoPreamp: true, Bands: []Band{}, Dyn: dyn}},
		{Name: "Footsteps", BuiltIn: true, Desc: "Competitive FPS: less rumble, sharper steps and reloads, quiet sounds lifted.",
			Sound: Sound{AutoPreamp: true, Dyn: fps, Bands: []Band{
				{true, "LSC", 120, -5, 0.7}, {true, "PK", 300, -2, 1.0},
				{true, "PK", 2200, 3, 1.2}, {true, "PK", 4200, 4.5, 1.0}, {true, "HSC", 11000, -1.5, 0.7}}}},
		{Name: "Immersive", BuiltIn: true, Desc: "Single-player and movies: fuller low end, open top.",
			Sound: Sound{AutoPreamp: true, Dyn: dyn, Bands: []Band{
				{true, "LSC", 90, 4.5, 0.7}, {true, "PK", 400, -1, 1.0}, {true, "PK", 3000, 1, 1.0}, {true, "HSC", 10000, 2.5, 0.7}}}},
		{Name: "Voice", BuiltIn: true, Desc: "Discord and dialogue: clean, forward voices.",
			Sound: Sound{AutoPreamp: true, Dyn: voice, Bands: []Band{
				{true, "HPQ", 90, 0, 0.71}, {true, "PK", 250, -3, 1.0}, {true, "PK", 2500, 3, 1.0}, {true, "PK", 5000, 1.5, 1.5}}}},
		{Name: "Bass", BuiltIn: true, Desc: "More thump without muddying the mids.",
			Sound: Sound{AutoPreamp: true, Dyn: dyn, Bands: []Band{
				{true, "LSC", 110, 6.5, 0.7}, {true, "PK", 350, -1.5, 1.2}}}},
		{Name: "Night", BuiltIn: true, Desc: "Heavy compression: explosions tamed, whispers audible.",
			Sound: Sound{AutoPreamp: true, Dyn: night, Bands: []Band{
				{true, "LSC", 100, -2, 0.7}, {true, "PK", 3000, 2, 1.0}}}},
		{Name: "League of Legends", BuiltIn: true, Desc: "Ability cues, pings and enemy voice lines stand out over team-fight noise.",
			Sound: Sound{AutoPreamp: true, Dyn: lol, Bands: []Band{
				{true, "LSC", 110, -2.5, 0.7}, {true, "PK", 350, -1.5, 1.0},
				{true, "PK", 2500, 2.5, 1.0}, {true, "PK", 6000, 1.5, 1.2}}}},
		{Name: "Overwatch", BuiltIn: true, Desc: "Footstep thump plus the high-end detail that tells you where enemies are; ult lines stay clear.",
			Sound: Sound{AutoPreamp: true, Dyn: ow, Bands: []Band{
				{true, "LSC", 80, -3, 0.7}, {true, "PK", 240, 1.5, 1.4}, {true, "PK", 900, -1.5, 1.0},
				{true, "PK", 3500, 3.5, 1.0}, {true, "HSC", 9000, 1, 0.7}}}},
		{Name: "Discord", BuiltIn: true, Desc: "Friends' voices clear and even: rumble cut, harsh S sounds softened, quiet talkers lifted.",
			Sound: Sound{AutoPreamp: true, Dyn: disc, Bands: []Band{
				{true, "HPQ", 100, 0, 0.71}, {true, "PK", 200, -2.5, 1.0},
				{true, "PK", 3000, 3, 1.0}, {true, "PK", 6500, -2, 2.5}}}},
	}
}

// ---------- config generation ----------

func autoPreamp(s Sound) float64 {
	peak := 0.0
	for i := 0; i < 400; i++ {
		f := 10 * math.Pow(2000, float64(i)/399)
		g := 0.0
		for _, b := range s.Bands {
			if b.On {
				g += bandResponse(b, f, 48000)
			}
		}
		if g > peak {
			peak = g
		}
	}
	return -math.Ceil(peak*10) / 10
}

// RBJ biquad magnitude in dB, mirrors the UI so the preamp matches the curve.
func bandResponse(b Band, f, fs float64) float64 {
	b0, b1, b2, a0, a1, a2 := bandCoefs(b, fs)
	w := 2 * math.Pi * f / fs
	c1, s1, c2, s2 := math.Cos(w), math.Sin(w), math.Cos(2*w), math.Sin(2*w)
	nr, ni := b0+b1*c1+b2*c2, -(b1*s1 + b2*s2)
	dr, di := a0+a1*c1+a2*c2, -(a1*s1 + a2*s2)
	return 10 * math.Log10((nr*nr+ni*ni)/(dr*dr+di*di))
}

func bandCoefs(b Band, fs float64) (b0, b1, b2, a0, a1, a2 float64) {
	w0 := 2 * math.Pi * b.Freq / fs
	cw, sw := math.Cos(w0), math.Sin(w0)
	q := b.Q
	if q <= 0 {
		q = 0.707
	}
	alpha := sw / (2 * q)
	A := math.Pow(10, b.Gain/40)
	switch b.Type {
	case "LSC":
		sq := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) - (A-1)*cw + sq)
		b1 = 2 * A * ((A - 1) - (A+1)*cw)
		b2 = A * ((A + 1) - (A-1)*cw - sq)
		a0 = (A + 1) + (A-1)*cw + sq
		a1 = -2 * ((A - 1) + (A+1)*cw)
		a2 = (A + 1) + (A-1)*cw - sq
	case "HSC":
		sq := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) + (A-1)*cw + sq)
		b1 = -2 * A * ((A - 1) + (A+1)*cw)
		b2 = A * ((A + 1) + (A-1)*cw - sq)
		a0 = (A + 1) - (A-1)*cw + sq
		a1 = 2 * ((A - 1) - (A+1)*cw)
		a2 = (A + 1) - (A-1)*cw - sq
	case "HPQ":
		b0, b1, b2 = (1+cw)/2, -(1 + cw), (1+cw)/2
		a0, a1, a2 = 1+alpha, -2*cw, 1-alpha
	case "LPQ":
		b0, b1, b2 = (1-cw)/2, 1-cw, (1-cw)/2
		a0, a1, a2 = 1+alpha, -2*cw, 1-alpha
	default: // PK
		b0, b1, b2 = 1+alpha*A, -2*cw, 1-alpha*A
		a0, a1, a2 = 1+alpha/A, -2*cw, 1-alpha/A
	}
	return
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func pluginDir(apo APOInfo) string {
	return filepath.Join(apo.InstallDir, "VSTPlugins", appName)
}

// Each plugin build gets its own file name, so an update never has to overwrite
// a DLL the Windows audio service currently has open.
func pluginFileName() string {
	h := sha256.Sum256(pluginDLL)
	return "TonebenchDynamics-" + hex.EncodeToString(h[:4]) + ".dll"
}

// installedPlugin finds a copy of this build's plugin in the plugin folder
// (any file name, so the one installed by older versions still counts).
func installedPlugin(apo APOInfo) string {
	dir := pluginDir(apo)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if !strings.HasPrefix(n, "tonebenchdynamics") || !strings.HasSuffix(n, ".dll") {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && bytes.Equal(b, pluginDLL) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func dynChunk(d Dynamics) string { return base64.StdEncoding.EncodeToString([]byte(dynText(d))) }

func dynText(d Dynamics) string {
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	return fmt.Sprintf("TBD1 on=1 thr=%.2f ratio=%.2f att=%.2f rel=%.2f knee=%.2f makeup=%.2f ceil=%.2f lim=%d",
		d.Thr, d.Ratio, d.Att, d.Rel, d.Knee, d.Makeup, d.Ceil, b2i(d.Limiter))
}

func f(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100+0, 'f', -1, 64) // +0 turns -0 into 0
}

// buildConfig leaves out what the mixer applies if split is true. See splitMain.
func buildConfig(st State, apo APOInfo, split bool) string {
	var sb strings.Builder
	sb.WriteString("# Written by Tonebench " + appVersion + " - edits here are overwritten.\n")
	if !st.Enabled {
		sb.WriteString("# Bypassed\nPreamp: 0 dB\n")
		return sb.String()
	}
	s := st.Sound
	pre := s.Preamp
	if s.AutoPreamp {
		pre = autoPreamp(s)
	}
	sb.WriteString("Preamp: " + f(clamp(pre, -30, 10)) + " dB\n")
	for _, b := range s.Bands {
		if !b.On {
			continue
		}
		fr := f(clamp(b.Freq, 10, 22000))
		q := f(clamp(b.Q, 0.1, 20))
		g := f(clamp(b.Gain, -24, 24))
		switch b.Type {
		case "HPQ", "LPQ":
			if split {
				continue
			}
			sb.WriteString(fmt.Sprintf("Filter: ON %s Fc %s Hz Q %s\n", b.Type, fr, q))
		case "LSC", "HSC", "PK":
			sb.WriteString(fmt.Sprintf("Filter: ON %s Fc %s Hz Gain %s dB Q %s\n", b.Type, fr, g, q))
		}
	}
	if s.Balance != 0 {
		bal := clamp(s.Balance, -1, 1)
		l, r := 0.0, 0.0
		if bal > 0 {
			l = 20 * math.Log10(math.Max(1-bal, 0.001))
		} else {
			r = 20 * math.Log10(math.Max(1+bal, 0.001))
		}
		sb.WriteString("Channel: L\nPreamp: " + f(l) + " dB\nChannel: R\nPreamp: " + f(r) + " dB\nChannel: all\n")
	}
	if s.Dyn.On && !split {
		if apo.PluginOK {
			sb.WriteString(fmt.Sprintf("VSTPlugin: Library \"%s\" ChunkData \"%s\"\n", apo.PluginPath, dynChunk(s.Dyn)))
		} else {
			sb.WriteString("# Compressor skipped: plugin not installed yet (run setup from the app)\n")
		}
	}
	return sb.String()
}

// ---------- persistence ----------

func (a *App) statePath() string   { return filepath.Join(a.dataDir, "state.json") }
func (a *App) presetsPath() string { return filepath.Join(a.dataDir, "presets.json") }

func (a *App) load() {
	a.state = State{Enabled: true, Active: "Flat", Sound: builtinPresets()[0].Sound}
	a.noSave = map[string]bool{}
	read := func(path string, v any) {
		msg, ok := loadJSON(path, v)
		a.noSave[path] = !ok
		if msg != "" {
			log.Println(msg)
			a.notice = strings.TrimSpace(a.notice + " " + msg)
		}
	}
	st := a.state
	read(a.statePath(), &st)
	a.state = st
	if a.state.Sound.Bands == nil {
		a.state.Sound.Bands = []Band{}
	}
	if len(a.state.Hotkeys) == 0 {
		a.state.Hotkeys = []string{"Flat", "Footsteps", "Immersive", "Voice", "Night"}
	}
	if !a.state.Initialized {
		// first run with tray/auto-switch: turn them on
		a.state.Initialized = true
		a.state.AutoSwitch = true
		if len(a.state.Rules) == 0 {
			a.state.Rules = defaultRules()
		}
	} else if a.state.Schema < 2 {
		a.state.Welcomed = true // already using it when the questions were added
	}
	a.state.Schema = 2
	if a.state.Rules == nil {
		a.state.Rules = []Rule{}
	}
	var user []Preset
	read(a.presetsPath(), &user)
	a.user = user
}

func (a *App) saveLocked() {
	a.mixLocked()
	a.saveError = ""
	_ = os.MkdirAll(a.dataDir, 0755)
	for path, v := range map[string]any{a.statePath(): a.state, a.presetsPath(): a.user} {
		if a.noSave[path] {
			continue
		}
		if err := saveJSON(path, v); err != nil {
			log.Println("save:", err)
			a.saveError = "Couldn't save your settings: " + err.Error()
		}
	}
}

// applyLocked writes Tonebench's Equalizer APO file. Caller holds a.mu.
func (a *App) applyLocked() {
	a.version++
	a.saveLocked()
	if a.onChange != nil {
		go a.onChange()
	}
	if a.install || !a.apo.Found || !a.apo.Writable { // nothing changes before Install is clicked
		return
	}
	a.lastError = ""
	dir := a.apo.ConfigDir
	if !a.writeConfigLocked(splitMain(a.state, a.devices)) {
		return
	}
	a.apo.Link = checkLink(dir)
	if a.apo.Link == linkFree && a.state.Enabled {
		a.linkLocked(false)
	}
	a.mixLocked()
}

func (a *App) writeConfigLocked(split bool) bool {
	if err := os.WriteFile(filepath.Join(a.apo.ConfigDir, includeFile), []byte(buildConfig(a.state, a.apo, split)), 0644); err != nil {
		a.lastError = "Couldn't write Equalizer APO config: " + err.Error()
		return false
	}
	return true
}

// linkLocked makes Equalizer APO use Tonebench's file. Caller holds a.mu.
func (a *App) linkLocked(keep bool) {
	if err := link(a.apo.ConfigDir, keep); err != nil {
		a.lastError = "Couldn't change Equalizer APO's config: " + err.Error()
	}
	a.apo.Link = checkLink(a.apo.ConfigDir)
	a.mixLocked()
}

// watchDevice notices when sound moves to another device, or when a driver or
// Windows update has taken Equalizer APO off the current one.
func (a *App) watchDevice() {
	devs := playbackDevices()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.busy {
		a.setDevicesLocked(devs)
	}
}

func (a *App) setDevicesLocked(devs []Device) {
	if slices.Equal(devs, a.devices) {
		return
	}
	split := splitMain(a.state, a.devices)
	a.devices, a.device = devs, Device{}
	a.version++
	learned := false
	for _, d := range devs {
		log.Printf("device %q: playing %v, attached %v, virtual %v", d.Name, d.Current, d.Attached, d.Virtual)
		if d.Current {
			a.device = d
		}
		if d.Attached && !slices.Contains(a.state.OnDevices, d.ID) {
			a.state.OnDevices = append(a.state.OnDevices, d.ID)
			learned = true
		}
	}
	if learned && !a.install {
		a.saveLocked()
	}
	if now := splitMain(a.state, devs); now != split && !a.install && a.apo.Found && a.apo.Writable {
		a.writeConfigLocked(now)
	}
	a.mixLocked()
}

func (a *App) askLocked() *Ask {
	return whatToAsk(a.devices, func(id string) bool { return slices.Contains(a.state.OnDevices, id) })
}

func (a *App) needsSetupLocked() bool {
	return !a.apo.Found || !a.apo.Writable || !a.apo.PluginOK || a.apo.PluginOpen || a.apo.Old || a.state.SetupRev < setupRev
}

// setup runs the admin step: everything that is still missing, in one go. id is the
// device to turn Tonebench on for; repair also checks one where it is on already.
func (a *App) setup(id string, repair bool) error {
	a.mu.Lock()
	if id == "" {
		id = a.setupDeviceLocked()
	}
	a.mu.Unlock()
	return a.elevated(id, true, func() error { return runSetupElevated(id, repair) })
}

// setupDeviceLocked picks the device when nobody chose one: where it is needed, or
// else one that has it already, in case it has to be repaired.
func (a *App) setupDeviceLocked() string {
	ask := a.askLocked()
	if ask != nil && ask.Kind != "double" && !slices.Contains(a.state.SkipDevices, ask.Device.ID) {
		return ask.Device.ID
	}
	if a.device.Attached {
		return a.device.ID
	}
	for _, d := range a.devices {
		if d.Attached {
			return d.ID
		}
	}
	return ""
}

// turnOff takes Tonebench off a device.
func (a *App) turnOff(id string) error {
	return a.elevated(id, false, func() error { return runDetachElevated(id) })
}

func (a *App) elevated(id string, on bool, run func() error) error {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return errors.New("Setup is already running.")
	}
	a.busy = true
	had := a.apo.Found
	a.mu.Unlock()

	err := run()
	a.refreshAPO()
	devs := playbackDevices()
	log.Printf("setup of %s, on %v: %v", id, on, err)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.busy, a.lastPing = false, time.Now()
	a.version++
	if !had && a.apo.Found {
		a.state.OwnEngine = true
	}
	done := err == nil || err == needsRestart || err == unconfirmed
	if done {
		without := func(ids []string) []string {
			return slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return x == id })
		}
		a.state.SkipDevices, a.state.OnDevices = without(a.state.SkipDevices), without(a.state.OnDevices)
		if !on {
			a.state.SkipDevices = append(a.state.SkipDevices, id)
		}
		a.state.Recheck = nil
		if err != nil {
			a.state.Recheck = &Recheck{Device: deviceName(devs, id), Failed: err == needsRestart, Boot: bootTime()}
		}
	}
	a.setDevicesLocked(devs)
	if !done {
		a.saveLocked()
		return err
	}
	if on {
		a.state.SetupRev = setupRev
		a.state.Enabled = true
	}
	a.applyLocked()
	a.saveLocked()
	return nil
}

func deviceName(devs []Device, id string) string {
	for _, d := range devs {
		if d.ID == id {
			return d.Name
		}
	}
	return "your headphones"
}

// watchLink notices when another program takes over Equalizer APO's config.
func (a *App) watchLink() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.install || !a.apo.Found || !a.apo.Writable {
		return
	}
	now := checkLink(a.apo.ConfigDir)
	if now == a.apo.Link || a.busy {
		return
	}
	log.Printf("Equalizer APO config: %s -> %s", a.apo.Link, now)
	a.apo.Link = now
	if now == linkFree && a.state.Enabled {
		a.linkLocked(false)
	}
	a.mixLocked()
	a.version++
}

func (a *App) allPresets() []Preset {
	out := builtinPresets()
	out = append(out, a.user...)
	return out
}

func (a *App) findPreset(name string) (Preset, bool) {
	for _, p := range a.allPresets() {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

func (a *App) applyPreset(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.applyPresetLocked(name) {
		return false
	}
	a.state.Enabled = true
	a.autoReason = ""
	a.applyLocked()
	return true
}

func (a *App) applyPresetLocked(name string) bool {
	p, ok := a.findPreset(name)
	if !ok {
		return false
	}
	a.state.Sound = p.Sound
	if a.state.Sound.Bands == nil {
		a.state.Sound.Bands = []Band{}
	}
	a.state.Active = name
	return true
}

// Snapshot for the tray menu.
func (a *App) trayInfo() (names []string, active string, enabled, auto bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.allPresets() {
		names = append(names, p.Name)
	}
	return names, a.state.Active, a.state.Enabled, a.state.AutoSwitch
}

func (a *App) setAutoSwitch(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state.AutoSwitch = on
	a.lastFgKey = ""
	if !on {
		a.autoReason = ""
	}
	a.version++
	a.saveLocked()
}

// ---------- automatic switching by foreground program ----------

// RunningApp is a program with a visible window, for the "add app" picker.
type RunningApp struct {
	Exe   string `json:"exe"`
	Title string `json:"title"`
}

// FgApp describes the program whose window is in front.
type FgApp struct {
	Exe   string // e.g. "Overwatch.exe" ("" if it couldn't be read)
	Title string // window title
	Own   bool   // Tonebench's own window
}

func matchRule(rules []Rule, fg FgApp) (Rule, bool) {
	for _, r := range rules {
		if fg.Exe != "" && strings.EqualFold(r.Exe, fg.Exe) {
			return r, true
		}
	}
	if fg.Exe == "" && fg.Title != "" {
		for _, r := range rules {
			if r.Name != "" && strings.Contains(strings.ToLower(fg.Title), strings.ToLower(r.Name)) {
				return r, true
			}
		}
	}
	return Rule{}, false
}

func (a *App) autoSwitchTick(fg FgApp) {
	if fg.Own || (fg.Exe == "" && fg.Title == "") {
		return // our own window, or nothing useful in front
	}
	key := strings.ToLower(fg.Exe)
	a.mu.Lock()
	own := fg.Exe != "" && a.state.Enabled && ownSound(a.state.Mix, fg.Exe)
	a.mu.Unlock()
	if own {
		return // it has a preset of its own, so the main one stays for the rest
	}
	if fg.Exe == "" {
		key = "title:" + fg.Title
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.state.AutoSwitch || key == a.lastFgKey {
		return
	}
	a.lastFgKey = key
	target, reason := "", ""
	if r, ok := matchRule(a.state.Rules, fg); ok {
		target, reason = r.Preset, r.Name+" is in front"
	} else if a.state.Fallback != "" {
		target, reason = a.state.Fallback, "No app rule for what's in front"
	}
	if target == "" {
		return
	}
	if a.state.Active == "" {
		// unsaved edits: don't throw them away
		a.autoReason = "Paused: save your changes as a preset to resume switching"
		a.version++
		return
	}
	if target == a.state.Active {
		if a.autoReason != reason {
			a.autoReason = reason
			a.version++
		}
		return
	}
	if a.applyPresetLocked(target) {
		a.autoReason = reason
		log.Printf("auto-switch: %q -> %s (%s)", fg.Exe, target, reason)
		a.applyLocked()
	}
}

func (a *App) runAutoSwitch() {
	for i := 1; ; i++ {
		time.Sleep(time.Second)
		a.autoSwitchTick(foregroundApp())
		if i%5 == 0 {
			a.watchLink()
			a.watchDevice()
		}
	}
}

func (a *App) toggleBypass() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state.Enabled = !a.state.Enabled
	a.applyLocked()
}

func (a *App) refreshAPO() {
	info := detectAPO()
	if info.Found {
		info.Writable = dirWritable(info.ConfigDir)
		info.Old = oldEngine(info.InstallDir)
		// The plugin is only installed/updated by the admin setup step.
		info.PluginPath = installedPlugin(info)
		info.PluginOK = info.PluginPath != ""
		if _, err := os.Stat(pluginDir(info)); err == nil {
			info.PluginOpen = pluginDirOpen(pluginDir(info))
		}
		info.Link = checkLink(info.ConfigDir)
	}
	a.mu.Lock()
	a.apo = info
	a.mu.Unlock()
}

func dirWritable(dir string) bool {
	p := filepath.Join(dir, ".tonebench-write-test")
	if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
		return false
	}
	_ = os.Remove(p)
	return true
}

// runSetup is executed in the elevated helper process.
// sid is the Windows user who asked for it, and the only one who gets write access.
// device is the playback device to turn Tonebench on for, if any.
func runSetup(sid, device string, repair bool) error {
	changed := false
	info := detectAPO()
	if !info.Found || oldEngine(info.InstallDir) {
		repair = repair || info.Found // an old one may never have worked on this device
		if err := installEngine(); err != nil {
			return err
		}
		info, changed = detectAPO(), true
		log.Println("installed Equalizer APO", engineVersion)
	}
	if err := grantConfigWrite(info.ConfigDir, sid); err != nil {
		return fmt.Errorf("granting access to %s: %w", info.ConfigDir, err)
	}
	pdir := pluginDir(info)
	if err := os.MkdirAll(pdir, 0755); err != nil {
		return err
	}
	// Remove the write access older versions granted: only admins may change code
	// that the Windows audio service loads.
	_ = lockPluginDir(pdir)
	keep := installedPlugin(info)
	if keep == "" {
		keep = filepath.Join(pdir, pluginFileName())
		if err := os.WriteFile(keep, pluginDLL, 0644); err != nil {
			return fmt.Errorf("installing the compressor: %w", err)
		}
	}
	// Tidy up older plugin builds. One still loaded by the audio service can't be
	// deleted right now; that's fine, it goes on a later run.
	if entries, err := os.ReadDir(pdir); err == nil {
		for _, e := range entries {
			n := strings.ToLower(e.Name())
			full := filepath.Join(pdir, e.Name())
			if strings.HasPrefix(n, "tonebenchdynamics") && strings.HasSuffix(n, ".dll") && !strings.EqualFold(full, keep) {
				_ = os.Remove(full)
			}
		}
	}
	if device != "" && (repair || !deviceAttached(device)) {
		return attachDevice(device, info.InstallDir) // restarts the audio service
	}
	if changed && restartAudio() != nil {
		return needsRestart
	}
	return nil
}

// removeSetup undoes runSetup. It runs in the elevated helper during uninstall.
func removeSetup(sid string, engineToo bool) error {
	info := detectAPO()
	if !info.Found {
		return nil
	}
	dir := pluginDir(info)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		removeOrDefer(filepath.Join(dir, e.Name()))
	}
	removeOrDefer(dir)
	_ = os.Remove(setupLog(info.InstallDir))
	if engineToo {
		return removeEngine()
	}
	return revokeConfigWrite(info.ConfigDir, sid)
}

// ---------- HTTP ----------

// knownDevice returns id if it is a device of this PC, or nothing.
func (a *App) knownDevice(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.devices {
		if d.ID == id {
			return id
		}
	}
	return ""
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *App) routes(token string) http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache") // an update must show its new UI
		files.ServeHTTP(w, r)
	})

	api := func(path string, h func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Token") != token {
				http.Error(w, "forbidden", 403)
				return
			}
			a.mu.Lock()
			a.lastPing = time.Now()
			a.mu.Unlock()
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			h(w, r)
		})
	}
	snapshot := func(w http.ResponseWriter) {
		a.mu.Lock()
		defer a.mu.Unlock()
		presets := a.allPresets()
		pre := a.state.Sound.Preamp
		if a.state.Sound.AutoPreamp {
			pre = autoPreamp(a.state.Sound)
		}
		ask := a.askLocked()
		if ask != nil && slices.Contains(a.state.SkipDevices, ask.Device.ID) {
			ask = nil
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": a.version, "state": a.state, "presets": presets, "apo": a.apo,
			"effectivePreamp": pre, "error": strings.TrimSpace(a.lastError + " " + a.saveError + " " + a.notice), "appVersion": appVersion,
			"config":     buildConfig(a.state, a.apo, splitMain(a.state, a.devices)),
			"needsSetup": a.needsSetupLocked(), "install": a.install, "unsupported": unsupportedPC(),
			"device": a.device, "devices": a.devices, "ask": ask,
			"autoReason": a.autoReason, "autostart": autostartEnabled(), "mixLimits": mixLimits(a.state, a.devices), "mixSplit": splitMain(a.state, a.devices), "update": a.update,
		})
	}
	api("/api/state", func(w http.ResponseWriter, r *http.Request) { snapshot(w) })
	api("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		v, win := a.version, a.window
		a.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"version": v, "window": win})
	})
	api("/api/claim", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.window = r.Header.Get("X-Window")
		a.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	api("/api/sound", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Sound   Sound  `json:"sound"`
			Enabled *bool  `json:"enabled"`
			Active  string `json:"active"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if body.Sound.Bands == nil {
			body.Sound.Bands = []Band{}
		}
		if len(body.Sound.Bands) > 16 {
			body.Sound.Bands = body.Sound.Bands[:16]
		}
		a.mu.Lock()
		a.state.Sound = body.Sound
		a.state.Active = body.Active
		if body.Enabled != nil {
			a.state.Enabled = *body.Enabled
		}
		a.applyLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/preset/apply", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.applyPreset(body.Name)
		snapshot(w)
	})
	api("/api/preset/save", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
			Desc string `json:"desc"`
			App  string `json:"app"` // save the sound of this program instead of the main one
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		name := strings.TrimSpace(body.Name)
		if name == "" || len(name) > 40 {
			http.Error(w, "bad name", 400)
			return
		}
		a.mu.Lock()
		for _, p := range builtinPresets() {
			if strings.EqualFold(p.Name, name) {
				a.mu.Unlock()
				http.Error(w, "That name belongs to a built-in preset", 400)
				return
			}
		}
		np := Preset{Name: name, Desc: body.Desc, Sound: a.state.Sound}
		if s, ok := a.appSoundLocked(body.App); ok {
			np.Sound = s
		}
		replaced := false
		for i := range a.user {
			if strings.EqualFold(a.user[i].Name, name) {
				a.user[i] = np
				replaced = true
			}
		}
		if !replaced {
			a.user = append(a.user, np)
		}
		sort.SliceStable(a.user, func(i, j int) bool { return strings.ToLower(a.user[i].Name) < strings.ToLower(a.user[j].Name) })
		if !a.useLocked(body.App, name) {
			a.state.Active = name
		}
		a.applyLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/preset/import", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name  string `json:"name"`
			Desc  string `json:"desc"`
			App   string `json:"app"`
			Sound Sound  `json:"sound"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "That file isn't a preset Tonebench can read", 400)
			return
		}
		name := strings.TrimSpace(body.Name)
		if name == "" {
			name = "Imported"
		}
		if len(name) > 40 {
			name = name[:40]
		}
		for _, p := range builtinPresets() {
			if strings.EqualFold(p.Name, name) {
				name += " (imported)"
			}
		}
		snd := body.Sound
		if snd.Bands == nil {
			snd.Bands = []Band{}
		}
		if len(snd.Bands) > 16 {
			snd.Bands = snd.Bands[:16]
		}
		valid := map[string]bool{"PK": true, "LSC": true, "HSC": true, "HPQ": true, "LPQ": true}
		for i := range snd.Bands {
			b := &snd.Bands[i]
			if !valid[b.Type] {
				b.Type = "PK"
			}
			b.Freq, b.Gain, b.Q = clamp(b.Freq, 10, 22000), clamp(b.Gain, -24, 24), clamp(b.Q, 0.1, 20)
		}
		snd.Preamp = clamp(snd.Preamp, -30, 10)
		snd.Balance = clamp(snd.Balance, -1, 1)
		if snd.Dyn.Ratio == 0 { // file without compressor settings
			snd.Dyn = defaultDynamics() // compressor off
		}
		a.mu.Lock()
		np := Preset{Name: name, Desc: body.Desc, Sound: snd}
		replaced := false
		for i := range a.user {
			if strings.EqualFold(a.user[i].Name, name) {
				a.user[i], replaced = np, true
			}
		}
		if !replaced {
			a.user = append(a.user, np)
		}
		sort.SliceStable(a.user, func(i, j int) bool { return strings.ToLower(a.user[i].Name) < strings.ToLower(a.user[j].Name) })
		if !a.useLocked(body.App, name) {
			a.applyPresetLocked(name)
		}
		a.state.Enabled = true
		a.autoReason = ""
		a.applyLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/preset/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		out := a.user[:0]
		for _, p := range a.user {
			if p.Name != body.Name {
				out = append(out, p)
			}
		}
		a.user = out
		if a.state.Active == body.Name {
			a.state.Active = ""
		}
		if _, still := a.findPreset(body.Name); !still {
			for i := range a.state.Mix {
				if a.state.Mix[i].Preset == body.Name {
					a.state.Mix[i].Preset = ""
				}
			}
			a.state.Mix = cleanMix(a.state.Mix)
		}
		a.applyLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/hotkeys", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Hotkeys []string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Hotkeys) > 9 {
			body.Hotkeys = body.Hotkeys[:9]
		}
		a.mu.Lock()
		a.state.Hotkeys = body.Hotkeys
		a.version++
		a.saveLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/setup", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Device string
			Repair bool
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if err := a.setup(a.knownDevice(body.Device), body.Repair); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		snapshot(w)
	})
	api("/api/device/off", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Device string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := a.knownDevice(body.Device)
		if id == "" {
			http.Error(w, "That device isn't connected any more.", 400)
			return
		}
		if err := a.turnOff(id); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		snapshot(w)
	})
	api("/api/recheck/done", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.state.Recheck = nil
		a.version++
		a.saveLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	// The one Install button: Equalizer APO, the device, and Tonebench itself.
	api("/api/install", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Autostart, AutoSwitch bool }
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		need, copyNeeded := a.needsSetupLocked() || a.askLocked() != nil, a.install
		a.mu.Unlock()
		if need {
			if err := a.setup("", false); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		}
		if copyNeeded {
			if err := installSelf(); err != nil {
				log.Println("install:", err)
				http.Error(w, "Couldn't copy Tonebench to your user folder: "+err.Error(), 500)
				return
			}
		}
		err := setAutostart(body.Autostart)
		a.setAutoSwitch(body.AutoSwitch)
		a.mu.Lock()
		if err != nil {
			a.lastError = "Couldn't change start with Windows: " + err.Error()
		}
		failed := a.lastError
		a.install, a.state.Welcomed = false, true
		a.applyLocked()
		a.lastError = strings.TrimSpace(failed + " " + a.lastError)
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/device/skip", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		if ask := a.askLocked(); ask != nil {
			a.state.SkipDevices = append(a.state.SkipDevices, ask.Device.ID)
		}
		a.version++
		a.saveLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		dir := a.apo.InstallDir
		a.mu.Unlock()
		err := openDeviceSelector(dir)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
	})
	api("/api/restore", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		if err := unlink(a.apo.ConfigDir); err != nil {
			a.lastError = "Couldn't change Equalizer APO's config: " + err.Error()
		} else {
			a.apo.Link = checkLink(a.apo.ConfigDir)
			a.state.Enabled = false
			a.saveLocked()
		}
		a.version++
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/link", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Keep bool }
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.linkLocked(body.Keep)
		a.version++
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Autostart   *bool   `json:"autostart"`
			AutoSwitch  *bool   `json:"autoSwitch"`
			Fallback    *string `json:"fallback"`
			Theme       *string `json:"theme"`
			UpdateCheck *bool   `json:"updateCheck"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Autostart != nil {
			if err := setAutostart(*body.Autostart); err != nil {
				a.mu.Lock()
				a.lastError = "Couldn't change start with Windows: " + err.Error()
				a.mu.Unlock()
			}
		}
		if body.AutoSwitch != nil {
			a.setAutoSwitch(*body.AutoSwitch)
		}
		if body.UpdateCheck != nil {
			a.mu.Lock()
			a.state.NoUpdateCheck = !*body.UpdateCheck
			a.version++
			a.saveLocked()
			a.mu.Unlock()
		}
		if body.Theme != nil {
			a.mu.Lock()
			a.state.Theme = *body.Theme
			a.version++
			a.saveLocked()
			a.mu.Unlock()
		}
		if body.Fallback != nil {
			a.mu.Lock()
			a.state.Fallback = *body.Fallback
			a.lastFgKey = ""
			a.version++
			a.saveLocked()
			a.mu.Unlock()
		}
		snapshot(w)
	})
	api("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if err := a.checkUpdate(); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		snapshot(w)
	})
	api("/api/update/open", func(w http.ResponseWriter, r *http.Request) {
		if err := a.openUpdate(); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		snapshot(w)
	})
	api("/api/mix", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Mix []MixApp }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		a.mu.Lock()
		a.state.Mix = cleanMix(body.Mix)
		a.lastFgKey = ""
		a.version++
		a.saveLocked()
		on := len(a.state.Mix) > 0
		a.mu.Unlock()
		// Windows remembers volumes. After a power cut Tonebench has to be there to
		// put them right, or a program would stay silent.
		if err := setMixStart(on); err != nil {
			log.Println("start for the mix:", err)
		}
		snapshot(w)
	})
	api("/api/mix/apps", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		install := a.install
		a.mu.Unlock()
		if install {
			http.Error(w, "Tonebench isn't set up yet.", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(a.mix.watch())
	})
	api("/api/rules", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Rules []Rule }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		clean := []Rule{}
		for _, ru := range body.Rules {
			ru.Exe = strings.TrimSpace(ru.Exe)
			if ru.Exe == "" {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(ru.Exe), ".exe") {
				ru.Exe += ".exe"
			}
			if strings.TrimSpace(ru.Name) == "" {
				ru.Name = strings.TrimSuffix(ru.Exe, filepath.Ext(ru.Exe))
			}
			clean = append(clean, ru)
		}
		a.mu.Lock()
		a.state.Rules = clean
		a.lastFgKey = ""
		a.version++
		a.saveLocked()
		a.mu.Unlock()
		snapshot(w)
	})
	api("/api/apps/running", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(runningApps())
	})
	api("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		go requestQuit()
	})
	api("/api/show", func(w http.ResponseWriter, r *http.Request) {
		go showUI()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	return mux
}

// helper runs an admin step. What it did goes to a log next to Equalizer APO, in a
// folder only admins can change.
func helper(step func() error) int {
	var out bytes.Buffer
	log.SetOutput(&out)
	err := step()
	log.Println("result:", err)
	if info := detectAPO(); info.Found {
		path := setupLog(info.InstallDir)
		old, _ := os.ReadFile(path)
		if len(old) > 64<<10 {
			old = nil
		}
		_ = os.WriteFile(path, append(old, out.Bytes()...), 0644)
	}
	return exitCode(err)
}

func main() {
	mode, rest, yes := "", []string{}, false
	for _, arg := range os.Args[1:] {
		switch {
		case arg == "--yes": // no questions, for scripted installs
			yes = true
		case strings.HasPrefix(arg, "--"):
			mode = arg
		default:
			rest = append(rest, arg)
		}
	}
	arg := func(i int) string {
		if i < len(rest) {
			return rest[i]
		}
		return ""
	}
	switch mode { // the admin helper: see runElevated
	case "--setup":
		os.Exit(helper(func() error { return runSetup(arg(0), arg(1), arg(2) == "repair") }))
	case "--detach":
		os.Exit(helper(func() error { return detachDevice(arg(1)) }))
	case "--remove-setup":
		os.Exit(exitCode(removeSetup(arg(0), arg(1) == "engine")))
	}
	dataDir := userDataDir()
	_, err := os.Stat(dataDir)
	freshData := os.IsNotExist(err)
	_ = os.MkdirAll(dataDir, 0755)
	if mode == "--uninstall" {
		uninstall(dataDir, yes)
		return
	}
	background := mode == "--background"
	// Started from a download: update the installed copy and hand over to it. If
	// there is none, run from here and let the window offer to install.
	installing := notInstalled() && !yes
	if !installing && selfInstall(dataDir, background) {
		return
	}

	// One Tonebench per signed-in user. An older one may still be closing.
	for i := 0; !claimInstance(); i++ {
		if background && i == 0 && callRunning(dataDir, "/api/ping") {
			return
		}
		allowForeground()
		if callRunning(dataDir, "/api/show") {
			return
		}
		if i == 20 {
			showError("Tonebench is already running but isn't responding. End Tonebench in Task Manager and try again.")
			os.Exit(1)
		}
		time.Sleep(500 * time.Millisecond)
	}
	_ = os.Rename(filepath.Join(dataDir, "tonebench.log"), filepath.Join(dataDir, "tonebench.old.log"))
	if lf, err := os.OpenFile(filepath.Join(dataDir, "tonebench.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644); err == nil {
		log.SetOutput(lf)
	}
	log.Println("Tonebench", appVersion)
	refreshInstallInfo()

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		showError("Tonebench couldn't start its local server:\n" + err.Error())
		os.Exit(1)
	}
	addr, token := ln.Addr().String(), newToken()
	if err := writeSession(dataDir, token, addr); err != nil {
		log.Println("session:", err)
	}

	a := &App{dataDir: dataDir, lastPing: time.Now(), install: installing, mix: newMixer()}
	go a.mix.run()
	a.load()
	a.refreshAPO()
	devs := playbackDevices()
	a.mu.Lock()
	if rc := a.state.Recheck; rc != nil && abs64(rc.Boot-bootTime()) > 120 {
		a.state.Recheck = nil // Windows has restarted since
	}
	a.setDevicesLocked(devs)
	a.applyLocked()
	if len(a.state.Mix) > 0 && !installing {
		_ = setMixStart(true)
	}
	a.mu.Unlock()

	srv := &http.Server{Handler: a.routes(token), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	log.Println("serving", addr)
	initUI("http://"+addr+"/#"+token, dataDir)
	closeWindows() // left over from a version that was force-closed
	go a.runAutoSwitch()
	go a.watchUpdates()
	go cleanUpdate()

	if os.Getenv("TONEBENCH_NO_WINDOW") != "" {
		select {}
	}
	if !background || installing {
		go showUI()
	}
	if installing {
		go a.quitIfClosed()
	}
	// Tray icon + hotkeys; returns when the user picks Quit.
	runTray(a)
	closeUI()
	a.mix.close()
	a.mu.Lock()
	if splitMain(a.state, a.devices) && !a.install && a.apo.Found && a.apo.Writable {
		a.writeConfigLocked(false) // Equalizer APO goes on without the mixer
	}
	a.mu.Unlock()
	log.Println("quit")
	// Closed without installing: leave nothing behind, except the note that
	// Equalizer APO is ours if setup got that far.
	if a.install && freshData && !a.state.OwnEngine {
		log.SetOutput(io.Discard)
		_ = os.RemoveAll(dataDir)
	}
}

// quitIfClosed ends Tonebench when its window is closed before installing.
func (a *App) quitIfClosed() {
	time.Sleep(20 * time.Second) // the first start of the window can be slow
	for quiet := 0; ; {
		time.Sleep(time.Second)
		a.mu.Lock()
		stop, idle := !a.install, time.Since(a.lastPing) > 5*time.Second && !a.busy
		a.mu.Unlock()
		if stop {
			return
		}
		if quiet++; !idle {
			quiet = 0
		}
		if quiet > 5 { // several in a row, so waking from sleep doesn't count
			requestQuit()
			return
		}
	}
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
