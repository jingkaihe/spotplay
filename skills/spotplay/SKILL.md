---
name: spotplay
description: Control Spotify with the spotplay CLI. Use when users want to search music or podcasts, look up tracks, albums, podcast episodes, artists' popular tracks, albums and play counts, control playback or Connect devices, manage the queue, library, or playlists.
---

# spotplay

`spotplay` is a Spotify remote control (not an audio player). Installation: https://github.com/jingkaihe/spotplay#install. Run `spotplay help [GROUP]` when unsure of syntax.

## Rules

1. Start with `spotplay --json auth status` (offline). If `configured` is false, ask the user to run `spotplay auth` in their own terminal; it is interactive and needs a browser. Never read `oauth.json` or print tokens.
2. Use `--json` for every command. Reads print Web API-shaped JSON; writes print the created object (for example `playlist create` prints its `id` and `uri`) or `null`. Take URIs and device IDs from output; never invent them.
3. Global flags can go before or after the command; use `--` before positional arguments that start with a dash.
4. Playback, queue, library and playlist edits are side effects. Act only when the user asked for that exact change. Never retry a failed write, and run `auth logout` only on request.
5. On HTTP 429, honour the cooldown in `auth status`. `--wait` retries a rate-limited read once.
6. Get names, artists, albums, cover art and play counts from spotplay rather than fetching open.spotify.com pages: `status` and `queue` include them, and `track info` looks up any track URIs in one call.

## Commands

```bash
spotplay --json search --type track --limit 5 'daft punk one more time'  # types: track album artist playlist show (or podcast) episode audiobook; limit 0-10
spotplay --json track info TRACK...        # up to 50 per call, in input order; unknown tracks are null
spotplay --json artist top ARTIST          # Popular list (10 tracks) with play counts and monthly listeners
spotplay --json artist albums [--limit 1-50] [--offset N] ARTIST   # albums, then singles and compilations
spotplay --json album tracks [--limit 1-50] [--offset N] ALBUM     # in order; cookie login adds play counts
spotplay --json podcast episodes [--limit 1-50] [--offset N] SHOW  # newest first, with release_date
spotplay --json status
spotplay --json devices
spotplay --json transfer DEVICE_ID
spotplay --json play [--device ID] [URI]   # no URI resumes; track/episode/album/artist/playlist
spotplay --json play --context ALBUM|PLAYLIST|ARTIST TRACK   # start TRACK and continue with the rest
spotplay --json pause|next|previous [--device ID]
spotplay --json volume [--device ID] 0-100
spotplay --json seek [--device ID] POSITION_MS
spotplay --json repeat [--device ID] off|track|context
spotplay --json shuffle [--device ID] on|off
spotplay --json queue
spotplay --json queue add [--device ID] URI   # track or episode
spotplay --json queue remove URI...           # every upcoming occurrence, up to 50; cookie login or --transport connect

spotplay --json library list [--type track|album|show|episode|audiobook] [--limit 1-50] [--offset N]
spotplay --json library save|remove|contains URI...   # up to 40
spotplay --json playlist list [--limit N] [--offset N]
spotplay --json playlist items [--limit N] PLAYLIST
spotplay --json playlist create [--public] [--description TEXT] 'Name'   # private by default
spotplay --json playlist add|remove PLAYLIST URI...                       # up to 100 tracks/episodes
```

URIs may be `spotify:TYPE:ID` or `https://open.spotify.com/...` links; `PLAYLIST`, `TRACK`, `ALBUM`, `ARTIST` and `SHOW` also accept a bare ID. Omitting `--device` targets the active device. If no device is listed, ask the user to open Spotify on one. Player control generally needs Premium.

Track objects carry `id`, `uri`, `name`, `artists[]` (with `uri`), `album` (with `uri` and `images[]`, largest first) and `duration_ms`. With the default cookie login, catalog results add `explicit` and `is_playable`, and `track info` and `artist top` add `playcount`. `artist top` follows Spotify's Popular order, which weighs recent listening; sort by `playcount` when the user asks for the most played tracks, and use `track info` for play counts of other tracks. `artist top` needs the cookie login; with OAuth, tell the user it is unavailable.

Episode objects carry `name`, `uri`, `duration_ms`, `release_date` and `show` (the podcast, with `name` and `uri`); podcasts from search carry `publisher`.

`--transport connect` (playback, devices, transfer, queue only) uses the unofficial private Connect protocol. Use it only when the user asks; the default picks the backend for the login.
