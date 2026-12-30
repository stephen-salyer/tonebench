# Changelog

## 2.0.1

- Changing "Everything" no longer changes apps that have their own sound. The compressor and low and high cuts in the main preset still reached them
- While "Everything" has a compressor or cut on and an app has its own sound, the other apps play about a twentieth of a second later. Tonebench says so when you click one

## 2.0.0

The first full release. New since 1.5:

- **EQ for each app.** Your apps are in a row at the top. Click one to give it its own preset, EQ and volume. No virtual cable or driver needed
- **One-click install.** Tonebench installs Equalizer APO and turns it on for your headphones
- **Devices.** Turn Tonebench on or off for each device. Works alongside Razer, SteelSeries Sonar, Voicemeeter and similar programs
- **A new look** with an EQ dial and three color themes
- **Update notice.** Tonebench tells you when there is a new version and opens its page

Changed since 2.0.0-beta.5:

- Names of apps that weren't playing no longer jump to the middle of the window
- Tonebench no longer downloads and runs updates by itself, which antivirus programs can mistake for malware

## 2.0.0-beta.5

- New: your apps are in a row at the top. Click one, and the dial, presets and volume all work on that app. This replaces the Mix window
- An app can have its own EQ without saving a preset first
- New: update from inside Tonebench. It shows what's new, checks the download and restarts
- Apps is now called Auto switch, and starts turned off for new users

## 2.0.0-beta.4

- New: Mix. Give Discord, Spotify or any other app its own volume and its own preset, while the game keeps the one on the dial. No virtual cable or driver needed
- Apps can go up to 200%, with a limiter
- An app with its own preset no longer changes the main one when it comes to the front

## 2.0.0-beta.3

- Fixed: with an Equalizer APO from before version 1.4, Tonebench kept asking for a restart and Devices said DeviceSelector.exe was not found. Setup now updates Equalizer APO and keeps its settings
- Fixed: the Devices button started Equalizer APO's Device Selector in a way that kept it from opening
- Devices is now a list in Tonebench: turn it on, off or repair it for each device
- Works with devices added by Razer, SteelSeries Sonar, Voicemeeter and similar programs, and warns if the EQ could be applied twice
- Asks for a restart only when one may help, and at most once

## 2.0.0-beta.2

- One-click install: Tonebench now gets Equalizer APO, installs it and turns it on for your headphones, with one Windows prompt
- Checks that the EQ really runs on your device, and tries another way if it doesn't
- Offers to turn itself on when you switch to other headphones or speakers
- Uninstalling also removes Equalizer APO if Tonebench installed it

## 2.0.0-beta.1

First public beta.

- Keeps other Equalizer APO settings: asks before replacing them, and backs them up
- An uninstaller that puts everything back
- Asks before starting with Windows
- Damaged settings files are set aside and the last good copy is used
- Only your own Windows account gets write access to Equalizer APO's config
- Several people on one PC can use it at the same time
- Fixed: "Start with Windows" could show as off when it was on, and Equalizer APO wasn't found outside its default folder
- Fixed: a faulty audio sample from another program could silence the compressor
