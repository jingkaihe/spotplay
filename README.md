# spotplay

Control Spotify from your terminal: search for music, manage your library and playlists, and control playback on a Spotify Connect device. Spotplay is a remote control, not an audio player. It signs in with **Spotify OAuth**.

## Install

spotplay runs on macOS and Linux on `amd64` and `arm64`. Install it with [Homebrew](https://brew.sh/):

```sh
brew install jingkaihe/essentials/spotplay
spotplay version
```

Run `brew upgrade spotplay` to update. Or install it globally with [mise](https://mise.jdx.dev/):

```sh
mise use -g github:jingkaihe/spotplay
spotplay version
```

By default, mise ignores releases published in the past 24 hours. To install a newer release sooner, pin its version, for example `mise use -g github:jingkaihe/spotplay@0.1.0`. A pinned version doesn't update until you run `mise use -g` again.

To install manually, download the archive for your platform from a [GitHub release](https://github.com/jingkaihe/spotplay/releases). Archives are named like `spotplay_0.1.0_darwin_arm64.tar.gz`. Compare its SHA-256 with the release's `checksums.txt` and put `spotplay` on your `PATH`:

```sh
tar -xzf spotplay_0.1.0_darwin_arm64.tar.gz spotplay
mkdir -p ~/.local/bin
install -m 0755 spotplay ~/.local/bin/spotplay   # any directory on your PATH works
spotplay version
```

If macOS reports that it can't verify a binary downloaded with a browser, clear the quarantine flag with `xattr -d com.apple.quarantine ~/.local/bin/spotplay`.

To build from a checkout instead, use [mise](https://mise.jdx.dev/) to install the pinned Go 1.27.3 toolchain, then install the CLI into Go's bin directory (`GOBIN`, or `~/go/bin` by default), which must be on your `PATH`:

```sh
mise trust       # after reviewing mise.toml
mise install
mise run deps
mise exec -- go install .
spotplay version
```

`spotplay version` (or `spotplay --version`) prints the version, commit, build time, Go version and platform. Release binaries carry the release version. Binaries built from a Git checkout report the module version and commit that Go records.

## Sign in

1. Create an app in the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard) and select **Web API**. For a development-mode app, Spotify requires a Premium app owner. Add any additional test accounts under **Users Management**.
2. Register and save this exact **Redirect URI**: `http://127.0.0.1:43821/callback`. Use `127.0.0.1`, not `localhost`. Copy the **Client ID**; you don’t need the client secret.
3. Start onboarding in your terminal:

   ```sh
   spotplay auth
   ```

   Paste the **Client ID** at the prompt. Spotplay saves it for next time, then prints a Spotify URL. Open that URL **on the same computer** and keep the CLI running until it confirms login. If `SPOTPLAY_CLIENT_ID`, `--client-id`, or the settings file already supplies an ID, spotplay skips the prompt and does not rewrite the settings. Without a terminal, an ID must already be configured.

### Where are settings and credentials stored?

- **Public client ID:** new installations save it to `~/.config/spotplay/config.toml` on macOS and Linux (or `$XDG_CONFIG_HOME/spotplay/config.toml` if set). See [Settings](#settings) for overrides.
- **OAuth credentials:** on macOS the file is `~/Library/Application Support/spotplay/oauth.json`. On Linux it is `spotplay/oauth.json` under `$XDG_CONFIG_HOME` (default `~/.config`). This is plaintext JSON containing the access token, refresh token, expiry, and client ID; it is **not** a Keychain entry. The file is owner-only (`0600`) on Unix. Do not share or commit it.

Spotplay uses [Authorization Code with PKCE](https://developer.spotify.com/documentation/web-api/tutorials/code-pkce-flow) and refreshes tokens automatically. Existing OAuth users do not need to sign in again.

```sh
spotplay auth status    # Local status, token expiry, and any API cooldown; no network request
spotplay auth logout    # Delete local credentials; keep the saved client ID and browser session
```

To revoke access at Spotify as well, remove the app from your [account’s app settings](https://www.spotify.com/account/apps/).

## Everyday commands

Open Spotify on a phone, computer, or speaker before controlling playback. If no device appears, start playback there once. Player control generally requires Premium and a device that permits remote commands.

```sh
spotplay search --limit 5 'Daft Punk'
spotplay devices
spotplay transfer DEVICE_ID
spotplay play spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay queue add spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay queue
spotplay pause

spotplay library save spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay library list --limit 10
spotplay playlist create 'Evening listening'
spotplay playlist add PLAYLIST_ID spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay --json playlist list
```

Use `spotplay help` for all commands or `spotplay help playlist` for a group. Put global flags before the command and command-specific flags before positional arguments. The queue supports listing and appending; playlists also support removing items.

## Web API or private Connect?

Both transports use the **same OAuth login**. The default (`auto`) uses Spotify’s public Web API for all commands. To explicitly use the unofficial private Connect protocol for playback, devices, transfer, or the queue:

```sh
spotplay --transport connect devices
spotplay --transport connect play --device DEVICE_ID
```

Search, library, and playlists require the Web API. Private Connect uses Connect State and, for writes, a Dealer WebSocket. Spotify may change the protocol or reject an OAuth token there; spotplay reports the error instead of silently switching transports. If your integration already has a Spotify-issued client token, `SPOTPLAY_CONNECT_CLIENT_TOKEN` can supply the optional Connect header; it is not a substitute for OAuth.

## Settings

Global settings use **flag > environment > settings file > default** precedence. TOML is the default. If the default TOML file doesn’t exist, spotplay still uses an existing `spotplay/config.yaml` in the OS user config directory. Use `--config FILE` or `SPOTPLAY_CONFIG` to select an existing TOML or YAML file; onboarding saves the prompted ID to the settings file in use.

| Flag / settings key | Environment variable | Default |
| --- | --- | --- |
| `--client-id` / `client-id` | `SPOTPLAY_CLIENT_ID` | Prompt during interactive login |
| `--transport` / `transport` | `SPOTPLAY_TRANSPORT` | `auto`; also `web` or `connect` |
| `--json` / `json` | `SPOTPLAY_JSON` | `false` |
| `--wait` / `wait` | `SPOTPLAY_WAIT` | `false` |

The settings file is optional and is **not** a token store. A minimal TOML example is `client-id = "your-client-id"`.

## Rate limits

HTTP 429 means Spotify is throttling requests, not that login failed. Spotplay records the `Retry-After` deadline and shares it across CLI invocations and both transports. Check `spotplay auth status` offline, or run `spotplay --wait library list` to wait and retry a rate-limited read at most once. Writes are never replayed automatically.

## Development

Run `mise run check` for formatting checks, race tests, vet, module verification, and a build. `mise tasks` lists individual tasks, including `fmt` and `tidy`. Go modules are pinned in `go.mod` and `go.sum`; tests use synthetic credentials and do not require a Spotify account.

Every push to a branch runs the same checks on Linux and macOS in GitHub Actions. The Linux job also validates the GoReleaser config and cross-compiles every release target.

### Releasing

[GoReleaser](https://goreleaser.com/), pinned in `mise.toml`, builds the macOS and Linux archives for `amd64` and `arm64` and stamps the version, commit and build time into each binary.

1. Set the new version in `VERSION.txt`, for example `0.2.0` or `0.2.0-beta.1`. Commit the change and push it.
2. Run `mise run release`. It requires a clean working tree, a `HEAD` that is already on `origin`, and either `GITHUB_TOKEN` or a `gh auth login` session. It runs `mise run check`, tags `HEAD` as `v0.2.0`, pushes the tag, and publishes the GitHub release. Versions with a suffix such as `-beta.1` are published as pre-releases. Finally, it starts the workflow that regenerates the Homebrew formula in [jingkaihe/homebrew-essentials](https://github.com/jingkaihe/homebrew-essentials) from the release's `checksums.txt`.

Run `mise run snapshot` to build the same archives into `dist/` without tagging or publishing anything.
