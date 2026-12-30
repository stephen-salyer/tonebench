# Privacy

Tonebench doesn't collect, store or send any personal data. It has no accounts, analytics, ads or crash reports.

It goes online for two things.

**Updates.** Once a day it asks GitHub for the list of Tonebench versions. Nothing about you or your PC is sent, but GitHub sees your IP address, as with any visit, under [its privacy statement](https://docs.github.com/site-policy/privacy-policies/github-general-privacy-statement). Turn this off in **Settings**. Tonebench never downloads an update itself. It opens the page in your browser.

**Equalizer APO.** If you click **Install** or **Run setup** and don't have Equalizer APO, or have an old version, it downloads that program from SourceForge. SourceForge and its mirror then see your IP address, as with any download, under [its own privacy policy](https://slashdotmedia.com/privacy-statement/).

- **Settings and presets** stay in `%APPDATA%\Tonebench` on your PC.
- **Switching by app** looks at the name and window title of the program in front, once a second. The program's file name is written to a local log when it causes a switch. The log is replaced each time Tonebench starts.
- **The window** is shown by Microsoft Edge with a separate profile, talking only to Tonebench on your own PC. Edge itself may contact Microsoft under [Microsoft's privacy statement](https://privacy.microsoft.com/privacystatement).
- **Your audio** is processed inside Windows by Equalizer APO. For an app with its own sound, Tonebench picks up that app's sound, changes it and plays it at once. That happens in memory only. No audio is ever saved or sent.
