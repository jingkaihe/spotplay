# spotplay

A Go CLI for controlling Spotify on an existing **Spotify Connect device**. It is a remote control, not an audio player. Playback and queue commands use Spotify’s [Player API](https://developer.spotify.com/documentation/web-api/reference/start-a-users-playback); search, library, and playlists use the corresponding Web API endpoints. Connect doesn’t expose a public API for those catalog operations.

## Build

Requires Go 1.25 or later. From this directory:

```sh
go build -o spotplay .
./spotplay help
```

Alternatively, `go install .` installs `spotplay` in your Go bin directory. The examples below use the local binary.

## Quickstart: sign in with your browser (recommended)

With Google Chrome installed, run:

```sh
./spotplay auth                 # Sign in on Spotify’s page in the window that opens
./spotplay search 'Daft Punk'   # Once sign-in completes
```

`./spotplay auth` is shorthand for `./spotplay auth --mode cookies --browser chrome`. No developer app or cookie copying is needed. Spotplay opens a visible browser window with a private, persistent profile dedicated to spotplay. You sign in directly with Spotify; spotplay does not open your personal Chrome profile or read raw cookies from it.

Subsequent commands use a cached, short-lived token. When it expires, spotplay reopens the **same dedicated profile** headlessly to get a fresh token. If Spotify requires you to sign in again, rerun `./spotplay auth`. To use Chromium instead, run `./spotplay auth --browser chromium`; set `SPOTPLAY_BROWSER` to an explicit browser executable path if needed. This browser is for sign-in, not playback.

Browser sign-in uses Spotify’s web player session, an unofficial method that Spotify can change. If the session lacks permission for a command, use OAuth instead.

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
./spotplay devices
```

Set only one cookie variable. Treat the value like a password. With an external cookie, spotplay obtains the token in an isolated, disposable browser profile, not your personal profile or spotplay’s persistent sign-in profile.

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
- If Spotify rate-limits a command, spotplay reports the retry delay when available. It does not automatically replay writes, which could otherwise enqueue or add the same item twice.

## Development

```sh
go test -race ./...
go vet ./...
```

The tests use synthetic credentials and local fixtures; no Spotify account, Chrome installation, or network access is needed once Go modules are downloaded.
To also run the optional browser smoke test, install Chrome or Chromium and run `SPOTPLAY_TEST_BROWSER=1 go test -run TestBrowserCookieFixture .`. It uses only a local fixture and a disposable test profile, not your personal or persistent sign-in profile.
