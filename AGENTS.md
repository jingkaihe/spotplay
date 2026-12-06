# spotplay development

## Toolchain and tasks

Use **mise** at the project root. `mise.toml` pins Go **1.27.3** and GoReleaser **2.20.4**; keep the Go version in `go.mod` in sync. After reviewing the config, run `mise trust`, `mise install`, then `mise run deps`. Go libraries are pinned by Go modules (`go.mod` / `go.sum`), not global installs.

| Task | Command |
| --- | --- |
| Download dependencies / tidy after import changes | `mise run deps` / `mise run tidy` |
| Add a module at a selected version | `mise exec -- go get module@version`, then `mise run tidy` |
| Format / check formatting only | `mise run fmt` / `mise run fmt-check` |
| Race tests / vet | `mise run test` / `mise run vet` |
| Build the root binary (`./spotplay`) | `mise run build` |
| Full pre-commit verification | `mise run check` |
| Build release archives into `dist/` without publishing | `mise run snapshot` |
| Tag `VERSION.txt` and publish a GitHub release | `mise run release` |

## Package boundaries

- `main.go` is the binary entry point; keep signal handling and exit codes here.
- `internal/cli` dispatches commands, renders help and auth status, and handles first-run onboarding. Prompt only on a terminal, only for login, and only when no client ID is configured. Prompts go to stderr.
- `internal/flags` creates pflag sets. `internal/config` resolves explicit flags, `SPOTPLAY_*` environment, settings file, then defaults with a fresh Viper instance. On macOS/Linux the default is `~/.config/spotplay/config.toml` (respect `XDG_CONFIG_HOME`); keep existing YAML configs readable. Persist only the prompted public client ID, never OAuth tokens or flag/environment overrides.
- `internal/commands` parses catalog and player flags into requests, validates Spotify URIs, and performs no I/O.
- `internal/auth` owns OAuth PKCE login, refresh, private token storage, offline credential inspection, and local logout cleanup. OAuth is the only user credential source.
- `internal/spotify` executes requests against the Web API or explicit private Connect transport, enforces cooldowns, and renders command results. Never retry writes automatically.
- `internal/version` holds build metadata. GoReleaser sets `Version`, `GitCommit` and `BuildTime` with `-X` ldflags; other builds fall back to `runtime/debug` build info. `internal/cli` handles `version` and `--version` before loading settings.
- `internal/testutil` provides isolated temporary homes and offline HTTP helpers. Keep unit tests alongside their package.

## Releases and CI

`VERSION.txt` holds the version that the next release publishes. `.goreleaser.yaml` builds `darwin` and `linux` on `amd64` and `arm64`; keep its ldflags package path in sync with `internal/version`. `scripts/release.sh` (run through `mise run release`) checks the tree and remote, runs `mise run check`, tags and pushes `vX.Y.Z`, runs GoReleaser, then dispatches `update-spotplay-formula.yml` in `jingkaihe/homebrew-essentials` to regenerate the Homebrew formula. Users install with `brew install jingkaihe/essentials/spotplay` or `mise use -g github:jingkaihe/spotplay`. `.github/workflows/test.yml` runs `mise run check` on every branch push on Linux and macOS and cross-compiles with GoReleaser on Linux.

## Conventions

Write readable, idiomatic Go; break up long lines and nested literals. Use offline fixtures: never read real accounts, log secrets, or commit credentials. When changing flags or auth behavior, update CLI help, tests, and the README together. Use one-line signed-off commits: `git commit -sm 'Subject'`.
