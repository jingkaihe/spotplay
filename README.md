# spotplay

Control Spotify from your terminal: search for music, manage your library and playlists, and control playback on a Spotify Connect device.

## Install

spotplay runs on macOS and Linux (`amd64` and `arm64`). Install it with [Homebrew](https://brew.sh/):

```sh
brew install jingkaihe/essentials/spotplay
```

Or with [mise](https://mise.jdx.dev/):

```sh
mise use -g github:jingkaihe/spotplay
```

mise skips releases published in the last 24 hours; pin a version such as `github:jingkaihe/spotplay@0.2.0` to install one sooner.

You can also download an archive from [GitHub releases](https://github.com/jingkaihe/spotplay/releases), check it against `checksums.txt`, and put `spotplay` on your `PATH`. If macOS blocks a browser-downloaded binary, run `xattr -d com.apple.quarantine /path/to/spotplay`.

Run `spotplay version` to confirm the install.

## Sign in

By default spotplay signs in with your Spotify web session, so you don't need a developer account:

1. Sign in to [open.spotify.com](https://open.spotify.com) in your browser.
2. Run `spotplay auth`, or `spotplay auth login --mode cookies` to select cookie login explicitly.

On macOS with Google Chrome, spotplay offers to import the session cookie for you (macOS may ask for Keychain access). Otherwise, paste the `sp_dc` cookie value from your browser's DevTools (Application → Cookies → `https://open.spotify.com`). For scripts, set `SPOTPLAY_SP_DC` or point `SPOTPLAY_COOKIE_FILE` at a file containing the value.

This sign-in uses the same unofficial APIs as the Spotify web player, which Spotify can change without notice. If commands start failing, sign in again or switch to OAuth.

### Spotify OAuth

To use Spotify's official Web API instead:

1. Create an app in the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard) and select **Web API**. Development-mode apps need a Premium owner; add other accounts under **Users Management**.
2. Add the redirect URI `http://127.0.0.1:43821/callback` exactly (use `127.0.0.1`, not `localhost`) and copy the **Client ID**. You don't need the client secret.
3. Run `spotplay auth login --mode oauth`, paste the Client ID, and open the printed URL on the same computer.

Set `SPOTPLAY_AUTH_MODE=oauth` to make OAuth the default. If both logins exist, the web session login takes precedence.

### Managing your login

```sh
spotplay auth status    # Show the saved login and token expiry (offline)
spotplay auth logout    # Delete the credentials stored on this computer
```

Credentials are stored owner-only in `~/Library/Application Support/spotplay/` on macOS and `$XDG_CONFIG_HOME/spotplay/` (default `~/.config/spotplay/`) on Linux. Don't share or commit these files. To revoke the web session login, sign out of open.spotify.com; to revoke OAuth, remove the app from your [Spotify account settings](https://www.spotify.com/account/apps/).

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

```sh
spotplay tui
spotplay tui --theme gruvbox-light --image-protocol none
```

`spotplay tui` shows what's playing with its cover art, the queue, and your devices, and lets you browse your music. It needs the web session login.

- **Playback:** space plays or pauses, `n` and `p` skip, ←/→ seek 10 seconds, `+`/`-` change the volume, `s` and `r` toggle shuffle and repeat, and `D` picks a device.
- **Browsing:** `/` searches songs, artists, albums, playlists, podcasts and episodes (tab switches between them), and `L` lists your playlists. ↑/↓ or `j`/`k` move, `u`/`d` move half a page as in vim, enter opens an artist, album, playlist or podcast, or plays a song and carries on with the rest of the album, playlist or artist. Episodes play on their own. `o` opens a song's album or an episode's podcast, `O` a song's artist, and esc goes back.
- **Editing:** `a` adds a song or episode to the queue, and `x` removes it from the queue or, after you confirm with `y`, from the playlist you're browsing.

Press `?` to list every key.

The gruvbox theme follows your terminal's light or dark background unless you choose `--theme gruvbox-dark` or `gruvbox-light`. Cover art uses the Kitty graphics protocol in Kitty and Ghostty and inline images in iTerm2. It's detected over SSH too, but not inside tmux or other multiplexers; `--image-protocol` overrides detection, and `none` turns it off.

The TUI reads playback every few seconds and shares the CLI's rate-limit cooldown, pausing its reads until it ends. It shows each change straight away and sends it once; if Spotify rejects it, the view goes back to what Spotify last reported.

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
