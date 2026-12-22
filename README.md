# Tonebench

A good-looking equalizer and compressor for Windows, with presets that switch by themselves when you open a game. It is a front end for [Equalizer APO](https://sourceforge.net/projects/equalizerapo/), so there's no virtual sound device and next to no added delay.

![The Tonebench window: presets on the left, the EQ wrapped around a dial, and settings on the right](docs/screenshot.png)

> **This is a beta.** It has been tested on very few PCs so far. If something sounds wrong, press **Ctrl+Alt+0** to turn processing off, and please [report it](../../issues).

## Features

- An EQ you shape by dragging points around a dial, with up to 16 points
- A compressor and limiter, to bring up quiet sounds and tame loud ones
- Presets for common uses and games, plus your own
- Automatic switching by the app in front, and global hotkeys
- Import and share presets, including Equalizer APO text files from Peace
- Three color themes

## Install

You need 64-bit Windows 10 or 11 and Microsoft Edge, which Windows includes.

1. Install [Equalizer APO](https://sourceforge.net/projects/equalizerapo/). Select your headphones or speakers when it asks, then restart Windows.
2. Download the zip from [Releases](../../releases), unzip it and run **Tonebench.exe**.
3. Click **Run setup** in Tonebench and approve the Windows prompt.

Until releases are signed, Windows may say "Windows protected your PC". Choose **More info**, then **Run anyway**. Each release lists a SHA-256 checksum you can compare first.

To update, run the new Tonebench.exe. Your presets and settings stay.

## What it changes on your PC

| What | Where |
|---|---|
| The app | `%LOCALAPPDATA%\Programs\Tonebench` |
| Settings, presets and a log | `%APPDATA%\Tonebench` |
| Start menu entry, and start with Windows if you choose it | Your user account only |
| Its own file, and a marked block that includes it | `Tonebench.txt` and `config.txt` in Equalizer APO's config folder |
| Write access for your user account | Equalizer APO's config folder |
| The compressor plugin | `VSTPlugins\Tonebench` in Equalizer APO's folder |

If Equalizer APO already has settings, Tonebench asks whether to run after them or replace them. Replaced settings are backed up.

## Uninstall

Go to Windows **Settings > Apps > Installed apps > Tonebench > Uninstall**. This puts your earlier Equalizer APO settings back, removes the compressor and the write access, and asks whether to keep your presets. Equalizer APO itself stays.

## Good to know

- **One preset at a time.** Windows mixes all sound into one stream before Equalizer APO gets it, so a game and Discord can't have different EQs at the same moment.
- **Bluetooth headsets:** use the "Headphones" (stereo) output. If nothing changes, open **Devices** and turn on the troubleshooting options for your headphones.
- **Anti-cheat:** Tonebench installs no driver and doesn't touch game processes. No anti-cheat vendor has reviewed it, though.
- **A known limit:** while you're signed in, any program you run can edit Equalizer APO's config, as with other Equalizer APO front ends. See [SECURITY.md](SECURITY.md).

## Privacy

Tonebench collects nothing and makes no internet connections. See [PRIVACY.md](PRIVACY.md).

## Code signing policy

Releases are not signed yet. The plan is to use free code signing provided by [SignPath.io](https://signpath.io), certificate by [SignPath Foundation](https://signpath.org), if the project is accepted. See [CODE_SIGNING.md](CODE_SIGNING.md).

## Build it yourself

You need [Go](https://go.dev/dl/) and MinGW-w64. On Windows, use Git Bash.

```sh
./build.sh          # makes dist/Tonebench.exe
cd app && go test .
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for how the code is laid out.

## License

[MIT](LICENSE). Other people's work is listed in [THIRD_PARTY.md](THIRD_PARTY.md). Game and product names belong to their owners, who aren't connected with Tonebench.
