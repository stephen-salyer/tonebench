"""Checks the mixer on Windows with real sound, with VB-CABLE as the default device: its recording
side is what a listener would hear."""
import json, math, os, shutil, subprocess, sys, time, urllib.request, wave
import numpy as np, sounddevice as sd, psutil
RATE = 48000
api = next(i for i, a in enumerate(sd.query_hostapis()) if "WASAPI" in a["name"])
mic = next(i for i, d in enumerate(sd.query_devices()) if d["hostapi"] == api and d["max_input_channels"] and "CABLE Output" in d["name"])
for n in ("game", "chat", "click", "blast"): shutil.copy("player.exe", n + ".exe")
bad = []
def check(ok, what): print("   " + ("ok: " if ok else "WRONG: ") + what); ok or bad.append(what)
def app(name, *a): p = subprocess.Popen([os.path.abspath(name + ".exe"), *map(str, a)]); time.sleep(1.5); return p
def level(x, hz):
    s = x[:len(x) // 4800 * 4800].reshape(-1, 4800); w = np.exp(-2j * np.pi * hz * np.arange(4800) / RATE)
    return round(float(20 * np.log10(max(np.median(abs((s * w).mean(1))) * 2, 1e-9))), 1)
def hear(secs=2, skip=.5):
    r = sd.rec(int(secs * RATE), RATE, channels=2, device=mic, extra_settings=sd.WasapiSettings(auto_convert=True), dtype="float32", blocking=True)[:, 0]
    return r[int(skip * RATE):]
def peak(f, db, q=1):
    A, w = 10 ** (db / 40), 2 * math.pi * f / RATE; al = math.sin(w) / 2 / q; a0 = 1 + al / A
    return [(1 + al * A) / a0, -2 * math.cos(w) / a0, (1 - al * A) / a0, -2 * math.cos(w) / a0, (1 - al / A) / a0]
def chain(*f): return " ".join(map(str, [1, 1, *sum((peak(*x) for x in f), [])]))
import winreg
with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Microsoft\Windows\CurrentVersion\MMDevices\Audio\Render") as k: DEVICES = [winreg.EnumKey(k, i) for i in range(winreg.QueryInfoKey(k)[0])]
class Mixer:
    def __init__(s, **env): s.p = subprocess.Popen(["mixer.exe"], stdin=subprocess.PIPE, stdout=open("mixer.log", "w"), stderr=subprocess.STDOUT, text=True, env={**os.environ, **env}); s.say("watch 1")
    def say(s, t): s.p.stdin.write(t + "\n"); s.p.stdin.flush()
    mode = 0
    def set(s, *apps, wait=2):
        s.say("begin\n" + "".join(f"dev\t{d}\t{s.mode}\n" for d in DEVICES) + "".join("\t".join(map(str, ["app", e + ".exe", g, own, ch, un, dyn])) + "\n" for e, g, own, ch, un, dyn in apps) + "end"); time.sleep(wait)
    def info(s, e): return next((a for a in json.loads(open("mixer.log").read().splitlines()[-1])["apps"] if a["exe"] == e + ".exe"), {})
    def close(s): s.p.stdin.close(); s.p.wait(5); time.sleep(.5)
FLAT = chain()
def own(e, g=1, ch=FLAT, un=FLAT, dyn="-"): return e, g, 1, ch, un, dyn
def vol(e, g): return e, g, 0, FLAT, FLAT, "-"

print("Windows", sys.getwindowsversion().build)
print("\n1. Volume only"); m = Mixer(); c = app("chat", "tone", 1000, 90)
base = level(hear(), 1000); m.set(vol("chat", .25)); check(abs(level(hear(), 1000) - base + 12) < .5, f"quarter volume is -12 dB")
m.set(); check(abs(level(hear(), 1000) - base) < .5, "and back")
print("\n2. Own EQ"); m.set(own("chat")); check(abs(level(hear(), 1000) - base) < .5, f"played again at the same level {m.info('chat')}")
m.set(own("chat", ch=chain((1000, -9)))); check(abs(level(hear(), 1000) - base + 9) < .5, "with its own -9 dB")
m.set(own("chat", g=.5)); check(abs(level(hear(), 1000) - base + 6) < .5, "at half volume")
m.set(own("chat", g=2)); check(abs(level(hear(), 1000) - base - 6) < .5, "at double volume")
m.set(own("chat", dyn="TBD1 on=1 thr=-40 ratio=4 att=10 rel=150 knee=0 makeup=0 ceil=-1 lim=1")); check(abs(level(hear(), 1000) - base + 15) < 1.5, f"with its own compressor ({level(hear(), 1000) - base:.1f} dB, expected -15)")
m.set(vol("chat", 0)); check(level(hear(), 1000) < -100, "silent at 0")
print("\n3. When something goes wrong"); m.set(own("chat")); m.close(); check(abs(level(hear(), 1000) - base) < .5, "Tonebench ends: volume is back")
m = Mixer(); m.set(own("chat")); m.p.kill(); time.sleep(.5); print("   mixer killed: heard", level(hear(), 1000))
m = Mixer(); time.sleep(2); check(abs(level(hear(), 1000) - base) < .5, "the next start brings the volume back"); 
m.set(own("chat")); m.p.kill(); c.kill(); time.sleep(1); c = app("chat", "tone", 1000, 60); print("   mixer killed and program restarted: heard", level(hear(), 1000)); 
m = Mixer(); m.set(own("chat")); c.kill(); time.sleep(1.5); m.close(); c = app("chat", "tone", 1000, 90); check(abs(level(hear(), 1000) - base) < .5, f"program closed with its own EQ, Tonebench gone, program starts: normal ({level(hear(), 1000)})")
m = Mixer(); m.set(own("chat")); c.kill(); c = app("chat", "tone", 1000, 90); check(abs(level(hear(), 1000) - base) < .5, "program restarts while Tonebench runs: normal")
m.set(vol("chat", .25)); c.kill(); time.sleep(1.5); m.close(); c = app("chat", "tone", 1000, 90); check(abs(level(hear(), 1000) - base) < .5, "the same with only a volume")
m = Mixer(); m.set(own("chat")); c2 = app("chat", "tone", 3000, 20); time.sleep(1); h = hear(); check(abs(level(h, 1000) - base) < .5 and abs(level(h, 3000) - base) < 1, f"two copies of one program both play ({level(h, 1000)}, {level(h, 3000)})")
c2.kill(); c.kill(); m.set()
for quiet in (0, 1):
    b = app("blast", "b", 400, 12); m.set(own("blast"), wait=.5); h = hear(6, .1); print("   a second, louder stream starts: peak", round(float(abs(h).max()), 3), " then", level(h[-RATE:], 400), level(h[-RATE:], 1200), m.info("blast")); check(abs(h).max() < .33 and abs(level(h[-RATE:], 1200) + 14) < 1, "no blast"); b.kill(); m.set()
m.close()

print("\n3b. Under way")
def lowest(h, hz):  # the quietest 20 ms
    s = h[:len(h) // 960 * 960].reshape(-1, 960); w = np.exp(-2j * np.pi * hz * np.arange(960) / RATE)
    return round(float(20 * np.log10(max((abs((s * w).mean(1)) * 2).min(), 1e-9))), 1)
import threading
m = Mixer(); c = app("chat", "tone", 1000, 60); m.set(own("chat")); check(abs(lowest(hear(3), 1000) + 20) < 1, "steady to begin with")
def later(f): t = threading.Thread(target=lambda: (time.sleep(.8), f())); t.start(); return t
def drag():
    for i in range(40): m.set(own("chat", g=1 - i * .0125, ch=chain((1000, 0), (3000, i / 10))), wait=.05)
t = later(drag); h = hear(4); t.join(); check(lowest(h, 1000) > -27.5, f"dragging the volume and EQ: no dropouts (lowest {lowest(h, 1000)}, ends at {level(h[-RATE // 2:], 1000)})")
def dips(h, hz, base): # 20 ms slices that aren't at the right level
    s = h[:len(h) // 960 * 960].reshape(-1, 960); w = np.exp(-2j * np.pi * hz * np.arange(960) / RATE)
    return int((abs(20 * np.log10(np.maximum(abs((s * w).mean(1)) * 2, 1e-9)) - base) > 1).sum())
n = app("game", "n", 0, 70); m.set(); plain = [dips(hear(6), 1000, -20) for _ in range(2)]
m.set(own("chat")); mixed = []; gaps = []
for _ in range(4): mixed.append(dips(hear(6), 1000, -20)); gaps.append(m.info("chat").get("gaps"))
print("   another program keeps opening sounds. Bad 20 ms slices in 5.5 s: untouched", plain, " mixed", mixed, " ran dry", gaps, m.info("chat"))
n.kill(); c.kill(); c = app("chat", "tone", 1000, 60); time.sleep(1); long = hear(30); print("   30 s alone:", dips(long, 1000, -20), "bad slices", m.info("chat")); check(dips(long, 1000, -20) <= 2, "steady for 30 s")
check(sum(mixed[1:]) <= sum(plain) + 3, "no dropouts from another program"); m.close()
m = Mixer(); c.kill(); c = app("chat", "i", 1000, 45); m.set(own("chat", ch=chain((1000, -9)))); states = []; loud = []
for _ in range(12):
    h = hear(2.5, 0); s2 = h[:len(h) // 960 * 960].reshape(-1, 960); w = np.exp(-2j * np.pi * 1000 * np.arange(960) / RATE)
    loud.append(round(float(20 * np.log10(max(np.sort(abs((s2 * w).mean(1)) * 2)[-6], 1e-9))), 1)); states.append(m.info("chat").get("own"))
check(all(states) and all(abs(x + 29) < 1 for x in loud), f"someone who talks now and then keeps their EQ: {loud}"); m.close(); c.kill(); c = app("chat", "tone", 1000, 60)
m = Mixer(TB_DEAF="1"); m.set(own("chat", ch=chain((1000, -9))), wait=6); x = level(hear(), 1000); check(abs(x + 20) < .5, f"a program that can't be recorded still plays ({x}) {m.info('chat')}"); m.close(); c.kill()

# A hiccup: the mixer stands still for a moment. The delay must not stay.
c.kill() if c.poll() is None else 0; c = app("chat", "tone", 1000, 40); m = Mixer(TB_STALL="1"); m.set(own("chat"), wait=7); x = m.info("chat"); check(x.get("hold", 99) <= 14, f"delay recovers after a hiccup: {x}"); m.close(); c.kill()

print("\n4. Delay"); c = app("click", "tone", 0, 200)
def clicks(h):
    d, i = [], 0
    while i < len(h):
        if h[i] > .15:
            a = max(0, i - 12000); q = np.flatnonzero(h[a:i - 24] > .00008)
            if len(q): d.append((i - a - q[0]) / 48)
            i += 12000
        else: i += 1
    return np.round(d, 1)
for margin in (144, 144):
    m = Mixer(TB_MARGIN=str(margin)); m.set(own("click"), wait=1.5); h = abs(hear(20, 0)); d = clicks(h)
    print(f"   margin {margin / 48:.1f} ms: delay {sorted(set(d))[:4]} ... {max(d) if len(d) else None} ms over {len(d)} clicks  {m.info('click')}"); m.close()
c.kill()

print("\n5. Together with Tonebench's EQ")
def ask(path, body):
    tok, addr = open(os.environ["APPDATA"] + r"\Tonebench\session").read().split()
    for left in (2, 1, 0): # Tonebench may answer and hang up before Python has sent everything
        try: return json.load(urllib.request.urlopen(urllib.request.Request(f"http://{addr}{path}", json.dumps(body).encode(), {"X-Token": tok, "Content-Type": "application/json"}), timeout=60))
        except ConnectionError:
            if not left: raise
def eq(bands):
    s = ask("/api/state", {})["state"]["sound"]
    s.update(bands=[dict(on=True, type="PK", freq=f, gain=g, q=1) for f, g in bands], autoPreamp=False, preamp=0); s["dyn"]["on"] = False
    ask("/api/sound", dict(sound=s, enabled=True, active="")); time.sleep(2)
g, c, m = app("game", "tone", 200, 60), app("chat", "tone", 4000, 60), Mixer(); eq([]); h = hear(); b1, b2 = level(h, 200), level(h, 4000)
eq([(200, -12), (4000, -12)]); undo = chain((200, 12), (4000, 12))
for raw in (1, 2):
    m.mode = raw; m.set(own("chat", ch=chain((4000, 6)), un=undo)); h = hear(); x, y = level(h, 200) - b1, level(h, 4000) - b2
    check(abs(x + 12) < .5 and abs(y - 6) < .5, f"game {x:.1f} (-12), chat {y:.1f} (+6), raw {m.info('chat').get('raw')}")
eq([]); g.kill(); c.kill(); m.mode = 0; m.set()

print("\n6. A real browser")
t = np.arange(RATE * 60) / RATE
with wave.open("tone.wav", "wb") as f: f.setparams((1, 2, RATE, 0, "NONE", "")); f.writeframes((3277 * np.sin(2 * np.pi * 1000 * t)).astype("<i2").tobytes())
open("tone.html", "w").write('<audio src="tone.wav" autoplay loop></audio>')
edge = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
b = subprocess.Popen([edge, "--user-data-dir=" + os.path.abspath("edge"), "--no-first-run", "--autoplay-policy=no-user-gesture-required", "file:///" + os.path.abspath("tone.html").replace(os.sep, "/")])
time.sleep(12); base = level(hear(), 1000); m.set(own("msedge", ch=chain((1000, -6)))); x = level(hear(), 1000) - base; check(abs(x + 6) < .5, f"Edge with its own -6 dB: {x:.1f}  {m.info('msedge')}")
b.kill(); m.close()

print("\n7. Through Tonebench itself")
def mix(*apps): r = ask("/api/mix", dict(mix=[dict(exe=e + ".exe", name=e, volume=v, preset=p) for e, v, p in apps])); time.sleep(3); return r
def run_value(): return subprocess.run(["reg", "query", r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run", "/v", "Tonebench Mix"], capture_output=True).returncode == 0
APP = os.environ["LOCALAPPDATA"] + r"\Programs\Tonebench"
g, c = app("game", "tone", 200, 170), app("chat", "tone", 4000, 170); eq([]); h = hear(); b1, b2 = level(h, 200), level(h, 4000)
apps = [a["exe"] for a in ask("/api/mix/apps", {})]; check({"game.exe", "chat.exe"} <= set(apps), f"lists the programs with sound: {apps}")
eq([(200, -12), (4000, -12)]); mix(("chat", 50, "Flat"))
def both(): h = hear(); return round(level(h, 200) - b1, 1), round(level(h, 4000) - b2, 1)
def near(got, *want): return all(abs(a - b) < .6 for a, b in zip(got, want))
x = both(); check(near(x, -12, -6), f"game through the dial, chat with Flat at half volume: {x}")
mix(("chat", 200, "")); x = both(); check(near(x, -12, -6), f"chat at 200% through the dial: {x}")
mix(("chat", 200, "Flat")); x = both(); check(near(x, -12, 6), f"chat at 200% with Flat: {x}")
s = ask("/api/state", {})["state"]["sound"]; s.update(preamp=-18, bands=[]); ask("/api/sound", dict(sound=s, enabled=True, active="")); time.sleep(2)
x = both(); check(near(x, -18, 6), f"dial 18 dB down, chat unaffected although it has to go in above full scale: {x}")
mix(("chat", 50, "Flat")); check(run_value(), "starts with Windows while in use")
ask("/api/sound", dict(sound=s, enabled=False, active="")); time.sleep(2); x = both(); check(near(x, 0, 0), f"switched off: {x}")
ask("/api/sound", dict(sound=s, enabled=True, active="")); time.sleep(2)
subprocess.run(["powershell", "-c", "Get-Process TonebenchMixer* | Stop-Process -Force"]); time.sleep(5); x = both(); check(near(x, -18, -6), f"mixer killed: Tonebench starts it again: {x}")
subprocess.run(["taskkill", "/F", "/IM", "Tonebench.exe"], capture_output=True); time.sleep(3); x = both(); check(near(x, -18, -18), f"Tonebench killed: chat is back to normal: {x}")
subprocess.Popen([APP + r"\Tonebench.exe", "--background"]); time.sleep(8); x = both(); check(near(x, -18, -6), f"Tonebench starts again: the mix is back: {x}")
c.kill(); c = app("chat", "tone", 4000, 100); time.sleep(1.5); x = both(); check(near(x, -18, -6), f"chat restarts: {x}")
def again(): # the test sounds don't survive a restart of the audio service
    global g, c; g.kill(); c.kill(); g, c = app("game", "tone", 200, 90), app("chat", "tone", 4000, 90)
dev = ask("/api/state", {})["device"]["id"]; r = ask("/api/setup", dict(device=dev, repair=True)); again(); time.sleep(3); x = both(); check(near(x, -18, -6), f"audio service restarted: the mix goes on: {x}")
subprocess.Popen([APP + r"\Tonebench.exe", "--uninstall", "--yes"]); time.sleep(35); again(); x = both(); check(near(x, 0, 0), f"uninstalled: {x}")
check(not run_value() and not os.path.exists(APP), "nothing left behind"); g.kill(); c.kill()
print("\nproblems:", bad); sys.exit(len(bad))
