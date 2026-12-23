# Changelog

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
