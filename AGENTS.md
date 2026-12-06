# spotplay

Go CLI for Spotify: Cobra commands, Viper settings. It's alpha software, so make breaking changes freely and don't add compatibility shims.

## Commands

Set up once with `mise trust && mise install && mise run deps`. Keep the Go version in `go.mod` in sync with `mise.toml`.

- `mise run check`: format check, race tests, vet, build and `go mod verify`. Run it before every commit.
- `mise run fmt` / `test` / `vet` / `build` / `tidy`
- Add a dependency: `mise exec -- go get mod@version`, then `mise run tidy`.
- `mise run snapshot` builds release archives into `dist/`. `mise run release` tags the version in `VERSION.txt` and pushes the tag. `.github/workflows/release.yml` tests it and publishes it with GoReleaser, then the script updates the Homebrew formula. It needs a clean, pushed tree with no untracked files and a `gh` login.

## Layout

- `main.go`: entry point, signal handling and exit codes.
- `internal/cli`: Cobra root (built fresh per run), wiring, auth status and onboarding. `version` runs before settings load.
- `internal/config`: settings precedence is flags, then `SPOTPLAY_*` env, then `~/.config/spotplay/config.toml` (XDG-aware; legacy YAML is still read), then defaults.
- `internal/commands`: command definitions, request building and URI validation. No I/O.
- `internal/auth`: sp_dc cookie login (default, `--mode cookies`), Chrome cookie import, OAuth PKCE (`--mode oauth`) and token storage.
- `internal/spotify`: backend execution, cooldowns and output.
- `internal/tui`: Bubble Tea TUI (`spotplay tui`), cookie login only. It builds every request with `commands.Build` from CLI arguments and sends it through `spotify.Execute`, so new TUI features start as CLI commands. It polls gently and queues writes one at a time. `termimage` (ported from kodelet) draws cover art with Kitty placeholders or iTerm2 images.
- `internal/version`: build metadata, set by GoReleaser ldflags.
- `internal/testutil`: temporary homes and offline HTTP helpers.

## Spotify caveats

- The backend follows the credential (`auth.TokenSource`). sp_dc tokens use pathfinder GraphQL and private Connect. OAuth tokens use the public Web API, because private services reject them with a 403. Never fall back from one backend to the other.
- The pathfinder query hashes, the Connect protocol and the TOTP secret (scraped from the web-player bundle) are unofficial and can change. Fail with a clear error.
- Never retry writes automatically. Player writes can return 200 with a non-JSON body; treat that as success.
- OAuth apps stay in Development Mode, so `playlist items` only works on playlists the user owns or collaborates on.
- Chrome import is macOS-only and reads the Keychain only after the user confirms. Keep builds CGo-free (`modernc.org/sqlite`).

## Rules

- Write readable, idiomatic Go. Break up long lines and nested literals.
- Keep tests offline. Never read real tokens or cookies, print secrets, or touch the user's account without asking (player writes change their real queue). Live tests are opt-in, for example `SPOTPLAY_LIVE_CHROME=1`.
- Prompt only on a terminal, on stderr, and only for a missing login credential. Save only the public client ID to config.
- testify: `require` for setup and anything later lines depend on, `assert` for independent checks, and only `assert` in HTTP handlers, transports and goroutines.
- When flags or auth change, update CLI help, tests and the README together.
- Other sessions may commit at the same time, so check `git status` and `git log` before committing. Commit with `git commit -sm 'one-line subject'`, starting with a lowercase letter.
