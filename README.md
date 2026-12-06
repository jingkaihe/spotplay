# spotplay

Control Spotify from your terminal: search for music, manage your library and playlists, and control playback on a Spotify Connect device. Spotplay is a remote control, not an audio player. It signs in with **Spotify OAuth**.

## Build

From a checkout, use [mise](https://mise.jdx.dev/) to install the pinned Go 1.27.3 toolchain and build the CLI:

```sh
mise trust       # after reviewing mise.toml
mise install
mise run deps
mise run build
./spotplay help
```

## Sign in

1. Create an app in the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard) and select **Web API**. For a development-mode app, Spotify requires a Premium app owner. Add any additional test accounts under **Users Management**.
2. Register and save this exact **Redirect URI**: `http://127.0.0.1:43821/callback`. Use `127.0.0.1`, not `localhost`. Copy the **Client ID**; you don’t need the client secret.
3. Run the command below. Open the URL it prints **on the same computer**, approve access in your browser, and leave the CLI running until it confirms login.

   ```sh
   SPOTPLAY_CLIENT_ID='your-client-id' ./spotplay auth
   ```

Spotplay uses [Authorization Code with PKCE](https://developer.spotify.com/documentation/web-api/tutorials/code-pkce-flow). After sign-in it stores the OAuth credential in the OS user config directory under `spotplay/oauth.json` (owner-only permissions on Unix) and automatically refreshes it. You don’t need to keep exporting the client ID. If you used cookie auth in an older release, sign in once with OAuth; existing OAuth users don’t need to sign in again.

```sh
./spotplay auth status    # Local status, token expiry, and any API cooldown; no network request
./spotplay auth logout    # Delete local credentials, not your Spotify browser session
```

To revoke access at Spotify as well, remove the app from your [account’s app settings](https://www.spotify.com/account/apps/).

## Everyday commands

Open Spotify on a phone, computer, or speaker before controlling playback. If no device appears, start playback there once. Player control generally requires Premium and a device that permits remote commands.

```sh
./spotplay search --limit 5 'Daft Punk'
./spotplay devices
./spotplay transfer DEVICE_ID
./spotplay play spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay queue add spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay queue
./spotplay pause

./spotplay library save spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay library list --limit 10
./spotplay playlist create 'Evening listening'
./spotplay playlist add PLAYLIST_ID spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
./spotplay --json playlist list
```

Use `./spotplay help` for all commands or `./spotplay help playlist` for a group. Put global flags before the command and command-specific flags before positional arguments. The queue supports listing and appending; playlists also support removing items.

## Web API or private Connect?

Both transports use the **same OAuth login**. The default (`auto`) uses Spotify’s public Web API for all commands. To explicitly use the unofficial private Connect protocol for playback, devices, transfer, or the queue:

```sh
./spotplay --transport connect devices
./spotplay --transport connect play --device DEVICE_ID
```

Search, library, and playlists require the Web API. Private Connect uses Connect State and, for writes, a Dealer WebSocket. Spotify may change the protocol or reject an OAuth token there; spotplay reports the error instead of silently switching transports. If your integration already has a Spotify-issued client token, `SPOTPLAY_CONNECT_CLIENT_TOKEN` can supply the optional Connect header; it is not a substitute for OAuth.

## Settings

Global settings use **flag > environment > YAML > default** precedence. Spotplay optionally reads `spotplay/config.yaml` under the OS user config directory (on macOS: `~/Library/Application Support/spotplay/config.yaml`). Use `--config FILE` or `SPOTPLAY_CONFIG` to choose another file.

| Flag / YAML key | Environment variable | Default |
| --- | --- | --- |
| `--client-id` / `client-id` | `SPOTPLAY_CLIENT_ID` | Unset; required at login |
| `--transport` / `transport` | `SPOTPLAY_TRANSPORT` | `auto`; also `web` or `connect` |
| `--json` / `json` | `SPOTPLAY_JSON` | `false` |
| `--wait` / `wait` | `SPOTPLAY_WAIT` | `false` |

The settings file is optional and is **not** a token store. A minimal example is `client-id: "your-client-id"`.

## Rate limits

HTTP 429 means Spotify is throttling requests, not that login failed. Spotplay records the `Retry-After` deadline and shares it across CLI invocations and both transports. Check `./spotplay auth status` offline, or run `./spotplay --wait library list` to wait and retry a rate-limited read at most once. Writes are never replayed automatically.

## Development

Run `mise run check` for formatting checks, race tests, vet, module verification, and a build. `mise tasks` lists individual tasks, including `fmt` and `tidy`. Go modules are pinned in `go.mod` and `go.sum`; tests use synthetic credentials and do not require a Spotify account.
