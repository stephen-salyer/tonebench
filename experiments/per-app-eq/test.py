"""Measures whether one app can get its own EQ. Run on Windows with VB-CABLE as the
default device: its recording side is what a listener would hear."""
import json, os, subprocess, sys, time, urllib.request
import numpy as np, sounddevice as sd
EXE, RATE = os.path.abspath("perapp.exe"), 48000
api = next(i for i, a in enumerate(sd.query_hostapis()) if "WASAPI" in a["name"])
mic = next(i for i, d in enumerate(sd.query_devices()) if d["hostapi"] == api and d["max_input_channels"] and "CABLE Output" in d["name"])

def start(*a): return subprocess.Popen([EXE, *map(str, a)], stdout=subprocess.PIPE, text=True)
def done(p):
    out = p.communicate(timeout=60)[0].strip()
    return f"[{p.returncode}] {out}"
def volume(p, level, mute): return done(start("volume", p.pid, level, mute))
def level(x, hz):
    s = x[:len(x) // 4800 * 4800].reshape(-1, 4800)
    w = np.exp(-2j * np.pi * hz * np.arange(4800) / RATE)
    return round(float(20 * np.log10(max(np.median(abs((s * w).mean(1))) * 2, 1e-9))), 1)
def hear(secs=2):
    r = sd.rec(int(secs * RATE), RATE, channels=2, device=mic, extra_settings=sd.WasapiSettings(auto_convert=True), dtype="float32", blocking=True)[:, 0]
    return r[RATE // 2:]
def capture(p, secs=2):
    c = start("capture", p.pid, secs, "cap.f32"); out = done(c)
    if c.returncode: print("   capture:", out)
    x = np.fromfile("cap.f32", "float32")[::2] if os.path.exists("cap.f32") else np.zeros(RATE)
    if os.path.exists("cap.f32"): os.remove("cap.f32")
    return x[len(x) // 4:] if len(x) > RATE else np.zeros(RATE)
def noise(x, hz):  # what is left besides the tone, relative to it
    x = x[:RATE]; t = np.arange(len(x)) / RATE
    m = np.c_[np.sin(2 * np.pi * hz * t), np.cos(2 * np.pi * hz * t)]
    k = np.linalg.lstsq(m, x, rcond=None)[0]; tone = m @ k
    return round(float(10 * np.log10(np.mean((x - tone) ** 2) / max(np.mean(tone ** 2), 1e-30) + 1e-30)), 1)

print("Windows", sys.getwindowsversion().build)
print("\n1. Can a silenced app still be recorded? (tone is -20 dB)")
app = start("tone", 1000, 60); time.sleep(2)
for name, v, m in [("untouched", 1, 0), ("muted", 1, 1), ("volume 0", 0, 0), ("volume 0.001", 0.001, 0), ("volume 0.0001", 0.0001, 0)]:
    r = volume(app, v, m); time.sleep(.5); c = capture(app); h = hear()
    print(f"   {name:14} heard {level(h, 1000):7} dB   recorded {level(c, 1000):7} dB   other sound in recording {noise(c, 1000)} dB   {r}")
volume(app, 1, 0); app.kill()

print("\n2. Two apps, Tonebench's EQ on, one app with its own EQ")
def ask(path, body):
    tok, addr = open(os.environ["APPDATA"] + r"\Tonebench\session").read().split()
    q = urllib.request.Request(f"http://{addr}{path}", json.dumps(body).encode(), {"X-Token": tok})
    return json.load(urllib.request.urlopen(q, timeout=400))
def eq(bands):
    s = ask("/api/state", {})["state"]["sound"]
    s.update(bands=[dict(on=True, type="PK", freq=f, gain=g, q=1) for f, g in bands], autoPreamp=False, preamp=0); s["dyn"]["on"] = False
    ask("/api/sound", dict(sound=s, enabled=True, active="")); time.sleep(2)
game, chat = start("tone", 200, 120), start("tone", 4000, 120); time.sleep(2)
eq([]); h = hear(); base = level(h, 200), level(h, 4000); print("   no EQ:                     game", base[0], " chat", base[1])
eq([(200, -12), (4000, -12)]); h = hear(); print("   Tonebench -12 on both:     game", level(h, 200) - base[0], " chat", level(h, 4000) - base[1])
V = 0.001
for raw in (0, 1):
    volume(chat, V, 0); rel = start("relay", chat.pid, 8, 1 / V, 4000, 6, raw); time.sleep(2.5); h = hear(3); out = done(rel)
    print(f"   chat relayed with +6, {'raw   ' if raw else 'normal'}: game {level(h, 200) - base[0]:.1f}  chat {level(h, 4000) - base[1]:.1f}   ({out})")
volume(chat, 1, 0); chat.kill(); game.kill(); eq([])

print("\n3. Delay added to the relayed app")
click = start("tone", 0, 60); time.sleep(2)
for raw in (0, 1):
    volume(click, 0.02, 0); rel = start("relay", click.pid, 9, 50, 1000, 0, raw); time.sleep(3); h = abs(hear(4)); out = done(rel)
    if h.max() < .05: print("   nothing heard", out); continue
    d, i = [], 0
    while i < len(h):
        if h[i] > .15:  # the relayed click; the quiet original came before it
            a = max(0, i - 12000); q = np.flatnonzero(h[a:i - 24] > .004)
            if len(q): d.append((i - a - q[0]) / 48)
            i += 12000
        else: i += 1
    print(f"   {'raw   ' if raw else 'normal'}: {np.round(d, 1)} ms   ({out})")
volume(click, 1, 0); click.kill()
