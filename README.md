# spotplay

A Go remote control for Spotify Connect devices, not an audio player. In cookie mode, playback uses Spotify’s **private Connect protocol**, not the public Player API. Search, library, and playlists still use the Web API because those operations aren’t part of Connect.

## Build

Requires Go 1.25 or later. From this directory:

```sh
go build -o spotplay .
./spotplay help
```

Alternatively, `go install .` installs `spotplay` in your Go bin directory. The examples below use the local binary.

## Quickstart: reuse a saved Chrome session

If you already signed in with spotplay:

```sh
./spotplay auth status                 # Local only; shows source, expiry and cooldown
./spotplay auth                        # Check for a usable spotplay Chrome session
./spotplay --transport connect devices # Read the private Connect cluster
./spotplay status                      # Same transport in cookie mode
```

These commands don’t launch Chrome, use CDP, install an extension, or read your personal Chrome cookie database. They read **spotplay’s own cached session**. Chrome’s `Local State` file does not contain a plaintext `sp_dc`. Spotplay does not decrypt cookies or retrieve the browser’s encryption key.

On a fresh installation or after the cookie-derived session expires, use [OAuth](#sign-in-with-oauth-instead) to sign in without CDP. The prior dedicated Google Chrome flow remains an explicit opt-in: `./spotplay auth --interactive`. Only that option uses browser automation; it never opens your everyday Chrome profile. Set `SPOTPLAY_BROWSER` if the Google Chrome executable is not detected.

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

## Sign in with OAuth instead

1. Open the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard), choose **Create app**, enter a name and description, and select **Web API**. A personal development-mode app currently requires a Premium app owner. If using another Spotify account to test, add it in the app’s **Users Management** settings.
2. Under **Redirect URIs**, add and **save this exact value**: `http://127.0.0.1:43821/callback`. Use the numeric loopback address, not `localhost`. Copy the app’s **Client ID** from Settings; you do **not** need the client secret.
3. Run:

   ```sh
   unset SPOTPLAY_SP_DC SPOTPLAY_COOKIE_FILE SPOTPLAY_ACCESS_TOKEN
   SPOTPLAY_CLIENT_ID='your-client-id' ./spotplay auth --mode oauth
   ```

4. Open the printed URL **on the same computer**, sign in to Spotify, and approve the permissions. Keep the CLI running until it confirms login. Then run `./spotplay devices` or `./spotplay search "Daft Punk"`. Login uses [Authorization Code with PKCE](https://developer.spotify.com/documentation/web-api/tutorials/code-pkce-flow); future commands refresh the token automatically. No repeated Client ID export is required.

`./spotplay auth login` remains a backward-compatible alias for `./spotplay auth --mode oauth`. OAuth credentials are stored in `spotplay/oauth.json` under the OS user config directory, with owner-only permissions on Unix.

### Existing tokens and external cookies

For API commands, `SPOTPLAY_ACCESS_TOKEN` takes precedence over all other credentials. If it is unset, an explicitly supplied `sp_dc` cookie (`SPOTPLAY_SP_DC` or `SPOTPLAY_COOKIE_FILE`) overrides the active sign-in mode. Unset these overrides to use the account selected by `spotplay auth`.

If you already have your own `sp_dc` value, point `SPOTPLAY_COOKIE_FILE` at a private file containing only that value (mode `0600` on Unix), or set `SPOTPLAY_SP_DC` at a hidden prompt in Bash or Zsh:

```sh
printf 'Spotify sp_dc (hidden): '; IFS= read -rs SPOTPLAY_SP_DC; printf '\n'
export SPOTPLAY_SP_DC
./spotplay auth --interactive   # Explicit opt-in to exchange the supplied cookie in Chrome
./spotplay devices
```

Set only one cookie variable. Treat the value like a password. With an external cookie, only `auth --interactive` obtains a new token in an isolated, disposable Chrome profile, not your personal profile or spotplay’s persistent sign-in profile.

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
To also run the optional browser smoke test, install Google Chrome and run `SPOTPLAY_TEST_BROWSER=1 go test -run TestBrowserCookieFixture .`. It uses only a local fixture and a disposable test profile, not your personal or persistent sign-in profile.
