# spotplay

Control Spotify from your terminal: search for music, manage your library and playlists, and control playback on a Spotify Connect device.

## Install

spotplay runs on macOS and Linux (`amd64` and `arm64`).

```sh
brew install jingkaihe/essentials/spotplay
# or
mise use -g github:jingkaihe/spotplay
```

Archives are also on [GitHub releases](https://github.com/jingkaihe/spotplay/releases). If macOS blocks a downloaded binary, run `xattr -d com.apple.quarantine /path/to/spotplay`.

## Sign in

Sign in to [open.spotify.com](https://open.spotify.com) in your browser, then run `spotplay auth`. On macOS with Chrome it offers to import your session; otherwise paste the `sp_dc` cookie from your browser's DevTools (Application → Cookies → `https://open.spotify.com`). For scripts, set `SPOTPLAY_SP_DC` or `SPOTPLAY_COOKIE_FILE` instead.

This web session login uses unofficial APIs that Spotify can change; if commands start failing, sign in again.

### Spotify OAuth

To use Spotify's official Web API instead, create an app in the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard) with **Web API** and the redirect URI `http://127.0.0.1:43821/callback`, then run `spotplay auth login --mode oauth` and paste its Client ID. The app's owner needs Premium, and other accounts must be added under **Users Management**.

With OAuth, `artist top` and the TUI aren't available, and `queue remove` needs `--transport connect`. If both logins exist, the web session login is used.

```sh
spotplay auth status    # Show the saved login (offline)
spotplay auth logout    # Delete the saved credentials
```

## Usage

Open Spotify on a phone, computer, or speaker before controlling playback; if no device appears, start playing there once. Playback control generally requires Spotify Premium.

```sh
spotplay search --limit 5 'Daft Punk'
spotplay track info spotify:track:3n3Ppam7vgaVa1iaRUc9Lp 0DiWol3AO6WpXZgp0goxAV
spotplay artist top spotify:artist:4tZwfgrHOc3mvqYlEYSvVi
spotplay artist albums spotify:artist:4tZwfgrHOc3mvqYlEYSvVi
spotplay album tracks spotify:album:2noRn2Aes5aoNVsU6iWThc
spotplay search --type podcast huberman
spotplay podcast episodes spotify:show:79CkJF3UJTHFV8Dse3Oy0P
spotplay devices
spotplay transfer DEVICE_ID
spotplay play spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay play --context spotify:album:2noRn2Aes5aoNVsU6iWThc spotify:track:0DiWol3AO6WpXZgp0goxAV
spotplay queue add spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay queue remove spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay pause

spotplay library save spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay library list --limit 10
spotplay playlist create 'Evening listening'
spotplay playlist add PLAYLIST_ID spotify:track:3n3Ppam7vgaVa1iaRUc9Lp
spotplay --json playlist list
```

`track info` looks up to 50 tracks at once; with the web session login it also shows their play counts. `artist top` lists the tracks on an artist's Popular list with play counts and needs the web session login, because Spotify no longer offers artist top tracks to OAuth apps. `search --type podcast` (or `show`) finds podcasts and `--type episode` their episodes; `podcast episodes` lists a podcast's episodes, newest first. `play --context` starts a track and carries on with the rest of its album, playlist or artist. `queue remove` takes tracks out of the upcoming queue, including those coming up from the album or playlist that's playing; the Web API can't do this, so with OAuth it needs `--transport connect`.

Run `spotplay help` to list commands, or `spotplay help playlist items` for a specific command. Global flags work before or after the command, and command flags can appear before or after positional arguments. Use `--` before arguments that start with a dash. Run `spotplay completion --help` for shell completion setup.

If Spotify rate-limits you (HTTP 429), spotplay remembers the cooldown across runs; `spotplay auth status` shows it. Add `--wait` to wait out the cooldown and retry a read once. Changes such as play, pause, or playlist edits are never retried.

## TUI

`spotplay tui` shows what's playing with its cover art and the queue, and lets you search, browse and control playback from the keyboard. It needs the web session login. Press `?` for keys.

- Playing a song from an album, playlist or artist carries on with the rest of it.
- The queue includes songs coming up from the album or playlist, and you can remove those too.
- The gruvbox theme follows your terminal's background; `--theme gruvbox-dark` or `gruvbox-light` fixes it.
- Cover art works in Kitty, Ghostty and iTerm2, including over SSH, but not inside tmux. `--image-protocol none` turns it off.
- The TUI shares the CLI's rate-limit cooldown and stops refreshing until it ends.

## Settings

Settings are resolved in the order **flag > environment variable > settings file > default**. The settings file is `~/.config/spotplay/config.toml` (or under `$XDG_CONFIG_HOME`); use `--config FILE` or `SPOTPLAY_CONFIG` to choose another TOML or YAML file. It never holds tokens.

| Flag / settings key | Environment variable | Default |
| --- | --- | --- |
| `--auth-mode` / `auth-mode` | `SPOTPLAY_AUTH_MODE` | `cookies`; or `oauth` |
| `--client-id` / `client-id` | `SPOTPLAY_CLIENT_ID` | Prompted during OAuth login |
| `--transport` / `transport` | `SPOTPLAY_TRANSPORT` | `auto`; or `web`, `connect` |
| `--json` / `json` | `SPOTPLAY_JSON` | `false` |
| `--wait` / `wait` | `SPOTPLAY_WAIT` | `false` |
| `tui --theme` / `theme` | `SPOTPLAY_THEME` | `auto`; or `gruvbox-dark`, `gruvbox-light` |
| `tui --image-protocol` / `image-protocol` | `SPOTPLAY_IMAGE_PROTOCOL` | `auto`; or `kitty`, `iterm2`, `none` |
| | `SPOTPLAY_SP_DC` / `SPOTPLAY_COOKIE_FILE` | Cookie for non-interactive sign-in |
| | `SPOTPLAY_NO_BROWSER_IMPORT=1` | Skip the Chrome cookie import offer |

`--transport auto` picks the right Spotify backend for your login. With OAuth, `--transport connect` sends playback commands through Spotify Connect, as the web session login always does.

## Development

The CLI uses Cobra for commands, flags, help, and completion, and Viper for settings resolution. The TUI uses Bubble Tea.

Use [mise](https://mise.jdx.dev/) to install the pinned toolchain, then run the checks:

```sh
mise trust && mise install && mise run deps
mise run check            # format check, race tests, vet, module verification, build
mise exec -- go install . # install spotplay from source
```

Tests run offline and don't need a Spotify account. CI runs `mise run check` on Linux and macOS for every push.

To release, set the new version in `VERSION.txt`, commit and push, then run `mise run release`. It tags and pushes the commit; GitHub Actions tests the tag and publishes the release with [GoReleaser](https://goreleaser.com/), then the script updates the Homebrew formula. `mise run snapshot` builds the archives into `dist/` without publishing.
