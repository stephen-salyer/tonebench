package main

import (
	"math"
	"math/cmplx"
	"strconv"
	"strings"
	"testing"
)

// response of a chain as the mixer will run it, in dB.
func chainResponse(t *testing.T, s string, hz float64) float64 {
	t.Helper()
	var n []float64
	for _, f := range strings.Fields(s) {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("bad number %q", f)
		}
		n = append(n, v)
	}
	if len(n) < 2 || (len(n)-2)%5 != 0 {
		t.Fatalf("bad chain %q", s)
	}
	z := cmplx.Exp(complex(0, -2*math.Pi*hz/48000))
	h := complex(n[0], 0)
	for c := n[2:]; len(c) > 0; c = c[5:] {
		h *= (complex(c[0], 0) + complex(c[1], 0)*z + complex(c[2], 0)*z*z) / (1 + complex(c[3], 0)*z + complex(c[4], 0)*z*z)
	}
	return 20 * math.Log10(cmplx.Abs(h))
}

func TestUndoIsExact(t *testing.T) {
	for _, p := range builtinPresets() {
		s := p.Sound
		s.Balance = 0.4
		keep := s.Bands[:0:0]
		for _, b := range s.Bands {
			if b.Type != "HPQ" && b.Type != "LPQ" {
				keep = append(keep, b)
			}
		}
		on, off := chain(soundPreamp(s), s.Balance, keep, false), chain(soundPreamp(s), s.Balance, s.Bands, true)
		for _, hz := range []float64{30, 100, 1000, 4000, 15000} {
			if d := chainResponse(t, on, hz) + chainResponse(t, off, hz); math.Abs(d) > 1e-6 {
				t.Errorf("%s at %v Hz: %v dB left", p.Name, hz, d)
			}
		}
	}
}

func TestMixText(t *testing.T) {
	a := &App{}
	st := State{Enabled: true, Sound: builtinPresets()[1].Sound, Mix: cleanMix([]MixApp{
		{Exe: "Discord.exe", Volume: 150, Preset: "Voice"},
		{Exe: "spotify.exe", Volume: 40},
		{Exe: "vlc.exe", Volume: 170},
		{Exe: "gone.exe", Volume: 100, Preset: "Deleted preset"},
		{Exe: "same.exe", Volume: 100},
		{Exe: "DISCORD.exe", Volume: 10},
		{Exe: "bad\tname.exe", Volume: 10},
	})}
	st.Sound.Dyn.On = false
	lines := strings.Split(strings.TrimSpace(mixText(st, a.findPreset, []Device{{ID: "{a}", Attached: true}}, true)), "\n")
	want := []string{"begin", "dev\t{a}\t1", "app\tDiscord.exe\t1.5\t1\t", "app\tspotify.exe\t0.4\t0\t1 1\t1 1\t-", "app\tvlc.exe\t1.7\t2\t1 1\t1 1\t-", "app\tgone.exe\t1\t0\t1 1\t1 1\t-", "end"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(lines[i], want[i]) {
			t.Errorf("line %d: got %.80q, want %q", i, lines[i], want[i])
		}
	}
	if !strings.Contains(lines[2], "TBD1 on=1") {
		t.Error("Voice should bring its compressor")
	}
	if got := mixText(st, a.findPreset, []Device{{ID: "{a}", Attached: true}}, false); !strings.Contains(got, "dev\t{a}\t0\n") {
		t.Error("undoes a preset that Equalizer APO isn't using")
	}
	st.Enabled = false
	if got := mixText(st, a.findPreset, nil, true); got != "begin\nend\n" {
		t.Errorf("off: %q", got)
	}
}

func TestDeviceModes(t *testing.T) {
	m := deviceModes([]Device{{ID: "sonar", Virtual: true}, {ID: "usb", Attached: true}, {ID: "hdmi"}, {ID: "bt", Attached: true}})
	if m["sonar"] != 2 || m["usb"] != 1 || m["hdmi"] != 0 || m["bt"] != 1 {
		t.Fatal(m)
	}
}

func TestSwitchingLeavesMixedAppsAlone(t *testing.T) {
	a := &App{dataDir: t.TempDir(), state: State{Enabled: true, AutoSwitch: true, Rules: defaultRules(), Active: "Overwatch", Mix: []MixApp{{Exe: "Discord.exe", Volume: 100, Preset: "Discord"}}}}
	a.autoSwitchTick(FgApp{Exe: "Discord.exe"})
	if a.state.Active != "Overwatch" {
		t.Fatalf("Discord in front changed the game's preset to %s", a.state.Active)
	}
	a.state.Mix = nil
	a.autoSwitchTick(FgApp{Exe: "Discord.exe"})
	if a.state.Active != "Discord" {
		t.Fatal("without its own preset, switching should work as before")
	}
}

func TestOwnSoundOfAnApp(t *testing.T) {
	a := &App{dataDir: t.TempDir(), state: State{Enabled: true}}
	mine := builtinPresets()[2].Sound
	a.state.Mix = cleanMix([]MixApp{{Exe: "Discord.exe", Volume: 100, Sound: &mine}, {Exe: "a.exe", Volume: 100, Preset: "Bass", Sound: &mine}})
	if len(a.state.Mix) != 2 || a.state.Mix[1].Sound != nil {
		t.Fatalf("got %+v", a.state.Mix)
	}
	if s, ok := a.appSoundLocked("discord.EXE"); !ok || len(s.Bands) != len(mine.Bands) {
		t.Fatal("the edited sound is lost")
	}
	if !a.useLocked("Discord.exe", "Voice") || a.state.Mix[0].Sound != nil || a.useLocked("", "Voice") || a.useLocked("other.exe", "Voice") {
		t.Fatal("picking a preset for an app")
	}
}

// The main compressor and cuts must not reach programs with their own sound.
func TestMainCompressorStaysAwayFromOwnSounds(t *testing.T) {
	a := &App{}
	voice, _ := a.findPreset("Voice")
	bt := []Device{{ID: "bt", Attached: true, Current: true}}
	st := State{Enabled: true, Sound: voice.Sound, Mix: []MixApp{{Exe: "Spotify.exe", Volume: 100, Preset: "Bass"}, {Exe: "vlc.exe", Volume: 50}}}
	cfg := buildConfig(st, APOInfo{PluginOK: true, PluginPath: "x.dll"}, splitMain(st, bt))
	if strings.Contains(cfg, "VSTPlugin") || strings.Contains(cfg, "HPQ") || !strings.Contains(cfg, "Fc 2500 Hz") {
		t.Errorf("config:\n%s", cfg)
	}
	var got []string
	for _, l := range strings.Split(mixText(st, a.findPreset, bt, true), "\n") {
		if p := strings.Split(l, "\t"); p[0] == "app" {
			got = append(got, p[1]+" "+p[2]+" "+p[3]+" "+strconv.FormatBool(p[6] != "-"))
		}
	}
	if s := strings.Join(got, ", "); s != "Spotify.exe 1 1 false, vlc.exe 0.5 1 true, * 1 1 true" {
		t.Error(s)
	}
	sonar := []Device{{ID: "s", Virtual: true, Current: true}, {ID: "bt", Attached: true}}
	if splitMain(st, sonar) || !mixLimits(st, sonar) || mixLimits(st, bt) {
		t.Error("behind another program's device it can't be split")
	}
	st.Mix = st.Mix[1:]
	if splitMain(st, bt) {
		t.Error("no program has its own sound: nothing to split, and no delay")
	}
}
