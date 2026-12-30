# Tonebench

A good-looking equalizer and compressor for Windows, with presets that switch by themselves when you open a game. It is a front end for [Equalizer APO](https://sourceforge.net/projects/equalizerapo/), so there's no virtual sound device and next to no added delay. Tonebench installs it for you.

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

1. Download the zip from [Releases](../../releases), unzip it and run **Tonebench.exe**.
2. Click **Install** and approve the Windows prompt.

That's all. If you don't have Equalizer APO, Tonebench downloads it from SourceForge, checks that it is the exact file expected, installs it and turns it on for the headphones or speakers you're using. Sound stops for a few seconds while this happens. A few PCs need a restart afterwards, and Tonebench says so if yours does.

When you switch to other headphones, Tonebench offers to turn itself on for them too. **Devices** at the bottom shows all of them.

An Equalizer APO from before version 1.4 is updated during setup. Its settings are kept.

### A volume and EQ for each app

The row at the top shows **Everything** and each app that has sound open. Click an app, then pick a preset, turn the dial or set its volume. Only that app changes: Footsteps for the game, Voice for Discord and Bass for Spotify, all at once.

- **Everything** is all sound that has no settings of its own. It has no added delay, so keep the game there.
- An app with its own preset, or above 100%, plays about 45 to 55 ms later. That's fine for chat and music, but video can look slightly out of sync.
- To do this, Tonebench turns the app down until you can't hear it and plays a processed copy. If you share that app's sound in Discord or OBS, others may hear it very quietly.
- When you stream in Discord, share the game's window, not the whole screen. With the whole screen, Discord also picks up Tonebench's copy of the voices, and friends can hear themselves.
- A few apps don't let Windows pick up their sound. They keep sounding like everything else.
- Closing Tonebench gives every app its normal volume back. While an app has its own sound Tonebench starts with Windows, so no app stays quiet after a power cut.
- It needs a recent Windows 10 or Windows 11.

### With Razer Synapse, SteelSeries Sonar, Voicemeeter and similar programs

These often add a sound device of their own, which passes the sound on to your real headphones. Turn Tonebench on for the real headphones, not for the program's device, or the EQ can be applied twice. Tonebench warns you about that. If the program has its own EQ, use that one or Tonebench's, not both.

Until releases are signed, Windows may say "Windows protected your PC". Choose **More info**, then **Run anyway**. Each release lists a SHA-256 checksum you can compare first.

To update, run the new Tonebench.exe. Your presets and settings stay.

## What it changes on your PC

| What | Where |
|---|---|
| The app | `%LOCALAPPDATA%\Programs\Tonebench` |
| Settings, presets and a log | `%APPDATA%\Tonebench` |
| Start menu entry, and start with Windows if you choose it | Your user account only |
| Its own file, and a marked block that includes it | `Tonebench.txt` and `config.txt` in Equalizer APO's config folder |
| Write access for your user account only | Equalizer APO's config folder |
| Equalizer APO, if you don't have it | `C:\Program Files\EqualizerAPO` |
| Equalizer APO turned on for a device, and a backup of what was there | That device's effect settings in the registry |
| The compressor plugin | `VSTPlugins\Tonebench` in Equalizer APO's folder |

If Equalizer APO already has settings, Tonebench asks whether to run after them or replace them. Replaced settings are backed up.

## Uninstall

Go to Windows **Settings > Apps > Installed apps > Tonebench > Uninstall**. This puts your earlier Equalizer APO settings back, removes the compressor, and asks whether to keep your presets. Equalizer APO is removed too if Tonebench installed it. If you had it before, it stays.

## Good to know

- **One preset at a time.** Windows mixes all sound into one stream before Equalizer APO gets it, so a game and Discord can't have different EQs at the same moment.
- **Bluetooth headsets:** use the "Headphones" (stereo) output. If nothing changes, open **Devices** and turn on the troubleshooting options for your headphones.
- **Anti-cheat:** Tonebench installs no driver and doesn't touch game processes. No anti-cheat vendor has reviewed it, though.
- **A known limit:** while you're signed in, any program you run can edit Equalizer APO's config, as with other Equalizer APO front ends. See [SECURITY.md](SECURITY.md).

## Privacy

Tonebench collects nothing. It goes online only to download Equalizer APO, when you run setup without it or with an old version, and to look for a new version of Tonebench on GitHub once a day. You can turn that off in Settings. See [PRIVACY.md](PRIVACY.md).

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
