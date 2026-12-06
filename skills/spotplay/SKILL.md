---
name: spotplay
description: Control Spotify with the spotplay CLI. Use when users want to search music, control playback or Connect devices, manage the queue, library, or playlists.
---

# spotplay

`spotplay` is a Spotify remote control (not an audio player); the binary must be on `PATH`. Run `spotplay help [GROUP]` when unsure of syntax.

## Rules

1. Start with `spotplay --json auth status` (offline). If `configured` is false, ask the user to run `spotplay auth` in their own terminal; it is interactive and needs a browser. Never read `oauth.json` or print tokens.
2. Use `--json` for reads; it prints the raw Spotify Web API response. Take URIs and device IDs from output; never invent them.
3. Global flags can go before or after the command; use `--` before positional arguments that start with a dash.
4. Playback, queue, library and playlist edits are side effects. Act only when the user asked for that exact change. Never retry a failed write, and run `auth logout` only on request.
5. On HTTP 429, honour the cooldown in `auth status`. `--wait` retries a rate-limited read once.

## Commands

```bash
spotplay --json search --type track --limit 5 'daft punk one more time'  # types: track album artist playlist show episode audiobook; limit 0-10
spotplay --json status
spotplay --json devices
spotplay transfer DEVICE_ID
spotplay play [--device ID] [URI]          # no URI resumes; track/episode/album/artist/playlist
spotplay pause|next|previous [--device ID]
spotplay volume [--device ID] 0-100
spotplay seek [--device ID] POSITION_MS
spotplay repeat [--device ID] off|track|context
spotplay shuffle [--device ID] on|off
spotplay --json queue
spotplay queue add [--device ID] URI       # track or episode

spotplay --json library list [--type track|album|show|episode|audiobook] [--limit 1-50] [--offset N]
spotplay library save|remove|contains URI...   # up to 40
spotplay --json playlist list [--limit N] [--offset N]
spotplay --json playlist items [--limit N] PLAYLIST
spotplay playlist create [--public] [--description TEXT] 'Name'   # private by default
spotplay playlist add|remove PLAYLIST URI...                       # up to 100 tracks/episodes
```

URIs may be `spotify:TYPE:ID` or `https://open.spotify.com/...` links; `PLAYLIST` also accepts a bare ID. Omitting `--device` targets the active device. If no device is listed, ask the user to open Spotify on one. Player control generally needs Premium.

`--transport connect` (playback, devices, transfer, queue only) uses the unofficial private Connect protocol. Use it only when the user asks; the default is the Web API.
