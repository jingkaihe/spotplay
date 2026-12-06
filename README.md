# spotplay

A Go remote control for Spotify Connect devices, not an audio player. In cookie mode, playback uses Spotify’s **private Connect protocol**, not the public Player API. Search, library, and playlists still use the Web API because those operations aren’t part of Connect.

## Build

Requires Go 1.25 or later. From this directory:

```sh
go build -o spotplay .
./spotplay help
```

Alternatively, `go install .` installs `spotplay` in your Go bin directory. The examples below use the local binary.

## Sign in using your existing Spotify login in Chrome

After the [one-time Spotify app setup](#oauth-app-setup), run:

```sh
SPOTPLAY_CLIENT_ID='your-client-id' ./spotplay auth --browser chrome --profile Default
./spotplay devices
```

This opens Spotify’s **OAuth consent page** in the selected Chrome profile. If Spotify recognizes your existing login, approve access without signing in again. Spotplay receives an authorization code, not the browser’s `sp_dc` cookie. For a different profile directory, use e.g. `--profile 'Profile 1'`. To open the link yourself instead, use `auth --mode oauth`.

Spotplay does not use Chrome DevTools Protocol (CDP), read Chrome’s cookie database, decrypt cookies, or install a browser extension. Existing spotplay web sessions from older releases remain usable until their cached access token expires. `./spotplay auth` checks that legacy cache offline; `./spotplay auth status` reports the selected credential source.

### Which protocol does a command use?

| Command | Cookie mode (default transport) | OAuth or explicit access token |
| --- | --- | --- |
| Devices, status, playback, transfer, queue | Private Connect State | Public Player API |
| Library, search, playlists | Public Web API | Public Web API |

To select a transport explicitly, put `--transport connect` or `--transport web` **before** the command. With `connect`, unsupported catalog commands fail locally. There is no automatic public API fallback on private protocol errors.

Connect reads fetch `/connect-state/v1/cluster`. To send a command, spotplay opens a Spotify Dealer WebSocket, registers a hidden, non-playing observer, sends the command to the chosen device, then unregisters. The device and queue JSON is normalized to the CLI’s existing output format. Spotify can change this unofficial protocol or reject a particular session. If your integration already has a Spotify-issued client token, `SPOTPLAY_CONNECT_CLIENT_TOKEN` can supply the optional private-service header; it does not replace user authentication.

### Signed in, but getting HTTP 429?

Login and request quotas are separate. A successful login followed by HTTP 429 means Spotify is throttling the API request; it does not mean you need to log in again. The response alone doesn’t tell you whether the limit is specific to your account, the application, or an endpoint.

```sh
./spotplay auth status           # Offline: effective credential source and any known cooldown
./spotplay --wait library list    # Wait for the cooldown; retry a rate-limited read at most once
```

After a 429, spotplay records Spotify’s `Retry-After` deadline (or uses 30 seconds if no usable header is supplied). Until then, even a command on another transport such as `devices` fails locally without sending another request. The deadline survives process exits and rebuilds; no token or cookie is stored with it. If Spotify issues another 429 after the deadline, the new deadline applies. Don’t run a retry loop. If cookie-mode requests are persistently rate limited even after waiting, OAuth with your own developer app is the supported integration and is also subject to quota.

## OAuth app setup

1. Open the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard), choose **Create app**, enter a name and description, and select **Web API**. A personal development-mode app currently requires a Premium app owner. If using another Spotify account to test, add it in the app’s **Users Management** settings.
2. Under **Redirect URIs**, add and **save this exact value**: `http://127.0.0.1:43821/callback`. Use the numeric loopback address, not `localhost`. Copy the app’s **Client ID** from Settings; you do **not** need the client secret.
3. Run:

   ```sh
   unset SPOTPLAY_SP_DC SPOTPLAY_COOKIE_FILE SPOTPLAY_ACCESS_TOKEN
   SPOTPLAY_CLIENT_ID='your-client-id' ./spotplay auth --mode oauth
   ```

4. Open the printed URL **on the same computer**, sign in to Spotify, and approve the permissions. Keep the CLI running until it confirms login. Then run `./spotplay devices` or `./spotplay search "Daft Punk"`. Login uses [Authorization Code with PKCE](https://developer.spotify.com/documentation/web-api/tutorials/code-pkce-flow); future commands refresh the token automatically. No repeated Client ID export is required.

`./spotplay auth login` remains a backward-compatible alias for `./spotplay auth --mode oauth`. OAuth credentials are stored in `spotplay/oauth.json` under the OS user config directory, with owner-only permissions on Unix.

### Existing credentials

For API commands, `SPOTPLAY_ACCESS_TOKEN` takes precedence and must be an already-authorized bearer token. For compatibility with older versions, `SPOTPLAY_SP_DC` or `SPOTPLAY_COOKIE_FILE` can still select a matching, unexpired spotplay cache entry. Neither can create or renew a session. Unset all three overrides to use the saved OAuth account.

### Sign out

`./spotplay auth logout` removes the dedicated browser profile and **both** local token caches (web session and OAuth). It does not touch your personal browser profile, delete a cookie file you supplied, unset shell variables, or revoke authorization at Spotify. To revoke OAuth authorization, remove the app from your [Spotify account](https://www.spotify.com/account/apps/).

## Use it

Open Spotify on a phone, desktop, or speaker before trying playback. Use a URI from search results or a Spotify share URL (quote URLs that contain shell metacharacters).

```sh
./spotplay search --type track --limit 5 'Daft Punk'
./spotplay devices
./spotplay transfer DEVICE_ID
./spotplay play spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay status
./spotplay queue add spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay queue
./spotplay pause

./spotplay library save spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay library contains spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay library list --limit 10
./spotplay playlist create 'Evening listening'   # private by default
./spotplay playlist add PLAYLIST_ID spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay playlist items PLAYLIST_ID
./spotplay --json playlist list
```

Use `./spotplay help` for volume, seek, shuffle, repeat, remove, and other commands. Put the global `--json` before the command and command-specific flags before positional arguments. Paging commands accept `--limit` and `--offset`. Successful empty responses are `null` in JSON mode.

### API limits worth knowing

- Playback control requires Premium and a non-restricted Connect device. If no device is listed, open the Spotify app and start playing there once. You can target a specific device, e.g. `./spotplay play --device DEVICE_ID`.
- The public queue API can **show and append**, but not remove, clear, or reorder queued items. Spotplay doesn’t simulate those operations by skipping songs.
- Playlist writes require permission on the target playlist; some development-mode endpoints also restrict which playlists can be read. An HTTP 403 may indicate insufficient scopes, a restricted device, or [development-mode restrictions](https://developer.spotify.com/documentation/web-api/concepts/quota-modes).
- `--wait` is read-only. Spotplay does not replay playback or library/playlist writes, which could otherwise enqueue or add the same item twice.

## Development

```sh
go test -race ./...
go vet ./...
```

The tests use synthetic credentials and local fixtures; no Spotify account, Chrome installation, or network access is needed once Go modules are downloaded.
