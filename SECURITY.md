# Security

## Reporting a problem

Please use **Report a vulnerability** on this repository's Security tab, not a public issue. Only the newest release gets fixes.

## How it is protected

- The interface is served on `127.0.0.1` only. Every request needs a random key made at each start and stored in your own user folder.
- The compressor plugin is code that the Windows audio service loads, so its folder can only be changed by an admin.
- Only the Windows account that ran setup gets write access to Equalizer APO's config folder. Versions before 2.0 gave it to every account; running setup again removes that.

## Known limit

Equalizer APO's config can tell the Windows audio service to load other plugins. A program already running under your account could edit it and get code into that service. Closing this fully needs a small helper service that checks each change. It is planned, not done.
