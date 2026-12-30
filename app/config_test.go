package main

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	apo := APOInfo{Found: true, InstallDir: `C:\Program Files\EqualizerAPO`, ConfigDir: `C:\Program Files\EqualizerAPO\config`, Writable: true, PluginOK: true}
	for _, p := range builtinPresets() {
		st := State{Enabled: true, Sound: p.Sound}
		c := buildConfig(st, apo, false)
		fmt.Printf("=== %s (auto preamp %.1f)\n%s", p.Name, autoPreamp(p.Sound), c)
		if i := strings.Index(c, "ChunkData \""); i > 0 {
			s := c[i+11:]
			s = s[:strings.Index(s, "\"")]
			b, _ := base64.StdEncoding.DecodeString(s)
			fmt.Println("   chunk:", string(b))
		}
	}
	// sanity: PK +6 at center freq
	if g := bandResponse(Band{true, "PK", 1000, 6, 1}, 1000, 48000); g < 5.99 || g > 6.01 {
		t.Fatal(g)
	}
	st := State{Enabled: true, Sound: Sound{Balance: 0.3, Bands: []Band{}}}
	fmt.Println(buildConfig(st, apo, false))
}
