# spotplay development

## Toolchain and tasks

Use **mise** at the project root. `mise.toml` pins Go **1.27.3**; keep the version in `go.mod` in sync. After reviewing the config, run `mise trust`, `mise install`, then `mise run deps`. Go libraries are pinned by Go modules (`go.mod` / `go.sum`), not global installs.

| Task | Command |
| --- | --- |
| Download dependencies / tidy after import changes | `mise run deps` / `mise run tidy` |
| Add a module at a selected version | `mise exec -- go get module@version`, then `mise run tidy` |
| Format / check formatting only | `mise run fmt` / `mise run fmt-check` |
| Race tests / vet | `mise run test` / `mise run vet` |
| Build the root binary (`./spotplay`) | `mise run build` |
| Full pre-commit verification | `mise run check` |

## Package boundaries

- `main.go` is the binary entry point; keep signal handling and exit codes here.
- `internal/cli` dispatches commands, renders help and auth status, and connects configuration to operations.
- `internal/flags` creates pflag sets. `internal/config` binds global pflags to Viper in a fresh instance per invocation. Precedence: explicit flags, `SPOTPLAY_*` environment, optional YAML, defaults. Never store tokens in Viper.
- `internal/commands` parses catalog and player flags into requests, validates Spotify URIs, and performs no I/O.
- `internal/auth` owns OAuth PKCE login, refresh, private token storage, offline credential inspection, and local logout cleanup. OAuth is the only user credential source.
- `internal/spotify` executes requests against the Web API or explicit private Connect transport, enforces cooldowns, and renders command results. Never retry writes automatically.
- `internal/testutil` provides isolated temporary homes and offline HTTP helpers. Keep unit tests alongside their package.

## Conventions

Write readable, idiomatic Go; break up long lines and nested literals. Use offline fixtures: never read real accounts, log secrets, or commit credentials. When changing flags or auth behavior, update CLI help, tests, and the README together. Use one-line signed-off commits: `git commit -sm 'Subject'`.
