# Security

## Reporting a problem

Please use **Report a vulnerability** on this repository's Security tab, not a public issue. Only the newest release gets fixes.

## How it is protected

- The interface is served on `127.0.0.1` only. Every request needs a random key made at each start and stored in your own user folder.
- The compressor plugin is code that the Windows audio service loads, so its folder can only be changed by an admin.
- Equalizer APO is downloaded over HTTPS and only run if it matches the SHA-256 built into Tonebench. The download sits in a folder that only admins can change.
- Updates come only from this repository's releases, over HTTPS, and are only run if they match the SHA-256 that GitHub lists for the file. They are not signed yet, so whoever controls the repository controls the updates.
- Equalizer APO lets every account on the PC change its config folder. Tonebench narrows that to the account that ran setup, and puts it back when uninstalled.

## Known limit

Equalizer APO's config can tell the Windows audio service to load other plugins. A program already running under your account could edit it and get code into that service. Closing this fully needs a small helper service that checks each change. It is planned, not done.
