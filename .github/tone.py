"""Plays a tone through the default device and prints how loud it comes out, in dB.

The virtual cable's output is what a listener would hear, after all effects.
"""
import sys
import numpy as np
import sounddevice as sd

hz, rate, seconds = float(sys.argv[1]), 48000, 3
api = next(i for i, a in enumerate(sd.query_hostapis()) if "WASAPI" in a["name"])
out = sd.query_hostapis(api)["default_output_device"]
mic = next(i for i, d in enumerate(sd.query_devices())
           if d["hostapi"] == api and d["max_input_channels"] and "CABLE Output" in d["name"])
print(sd.query_devices(out)["name"], "->", sd.query_devices(mic)["name"])
convert = sd.WasapiSettings(auto_convert=True)
t = np.arange(rate * seconds) / rate
tone = 0.25 * np.sin(2 * np.pi * hz * t)[:, None].repeat(2, 1).astype("float32")
rec = sd.playrec(tone, rate, channels=2, device=(mic, out), extra_settings=(convert, convert), blocking=True)[:, 0]
part = rec[rate:-rate // 2]
n = np.arange(len(part)) / rate
level = abs(np.mean(part * np.exp(-2j * np.pi * hz * n))) * 2  # only the tone itself
print(round(20 * np.log10(max(level, 1e-9)), 2))
