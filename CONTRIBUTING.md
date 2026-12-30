# Contributing

Bug reports are the most useful thing right now. Please include your Windows version, how your headphones connect, and `%APPDATA%\Tonebench\tonebench.log`.

## Where things are

| Path | What |
|---|---|
| `app/main.go` | Presets, EQ config, local server |
| `app/apoconfig.go` | Adding Tonebench to Equalizer APO's config and taking it out |
| `app/engine.go`, `app/engine_windows.go` | Getting Equalizer APO and turning it on for a device |
| `app/mix.go`, `mixer/mixer.cpp` | Own volume and preset for single apps. `mixer/test` measures it |
| `app/update.go` | Finding and installing updates |
| `app/store.go` | Saving settings, backups |
| `app/platform_windows.go` | Tray, hotkeys, window, install and uninstall |
| `app/platform_other.go` | Stand-ins so the app can be developed on Linux or macOS |
| `app/web/index.html` | The whole interface |
| `plugin/` | The compressor and limiter, in C |

## Working on it

Run `./build.sh plugin` once first, because the app embeds the plugin. To try the interface without Windows:

```sh
mkdir -p /tmp/apo/config && cd app
TONEBENCH_FAKE_APO=/tmp/apo TONEBENCH_DATA=/tmp/tb TONEBENCH_NO_WINDOW=1 go run .
```

Then open `http://127.0.0.1:47811/#KEY`, where KEY is the first word in `/tmp/tb/session`.

Please run `gofmt`, `go vet` and `go test` before a pull request, and add a test for anything that touches the user's files.

## Releasing

1. Change `app/VERSION` and add a section to `CHANGELOG.md`.
2. Push a tag with the same version, for example `v2.0.0-beta.5`. The release workflow tests, builds and makes a **draft** release. Check it, then publish it.

You can also create the tag by publishing a release on GitHub's release page. The workflow then adds the files and checksums a few minutes later.
