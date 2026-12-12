# Testing

This document is the manual + semi-automated test plan for `sonoscli`.

Goals:
- Catch regressions in discovery/topology, grouping, and playback control.
- Provide a repeatable “does this work on my network?” checklist.

## Prereqs

- Go `1.26+`
- `golangci-lint` installed (for `make lint` / `pnpm lint`)
- `ffmpeg` and `yt-dlp` installed for `play-url` checks
- Sonos speakers reachable on the local network (UDP SSDP + TCP 1400)

## Quick checks (automated)

Run from repo root:

- `pnpm -s build`
- `pnpm -s format:check`
- `pnpm -s test`
- `pnpm -s lint`
- `make ci`
- Optional: `go test ./... -coverprofile=coverage.out -covermode=atomic && go tool cover -func=coverage.out | tail -n 1`

Expected:
- All commands exit `0`
- CI should match `.github/workflows/ci.yml` (`gofmt`, coverage, `golangci-lint`, race tests, `go vet`)
- CI enforces a minimum total coverage of `75%` (statement coverage across `./...`) and a focused `85%` floor for the stream proxy package.
- The main CI job uses the preferred Go 1.27.5 toolchain from `go.mod`. A separate job tests the Go 1.26.0 source minimum with automatic toolchain switching disabled. Docker and release builds use the same patched toolchain.
- To verify release builds without publishing or creating tags, dispatch `release-unified.yml` on `main` with the current version and `dry_run: true`.

## Live network test plan (manual)

Notes:
- Some tests change grouping and playback. Prefer using a “test room” (e.g. `Office`).
- Default timeout is 15s. Use a higher `--timeout` if your network is very slow.

### 1) CLI basics

- `sonos --version` prints the version (matches `internal/cli/version.go`)
- `sonos --help` works
- `sonos <cmd> --help` works for core commands (`discover`, `status`, `group`, `open`, `scene`, `smapi`)

### 2) Discovery + topology

- `sonos discover --timeout 6s`
  - Expected: prints all visible rooms (name, IP, UUID)
- `sonos group status`
  - Expected: prints group coordinators + members
- `sonos status --name "<room>"`
  - Expected: prints speaker metadata + playback state

Regression checks:
- If SSDP multicast fails, discovery should fall back to subnet scan + topology and still find rooms.

#### 2.5) Discovery (advanced)

- `sonos discover --all` includes invisible/bonded devices (useful for debugging)
- `sonos discover --format json` prints structured results
- `sonos discover --format tsv` prints tab-separated output

### 3) Volume + mute

### 3.5) Config defaults

- `sonos config path` prints where config is stored
- `sonos config set defaultRoom "Office"` then run a command without `--name`/`--ip`:
  - `sonos volume get` (should target the default room)
- `sonos config set defaultTimeout 10s`, then `sonos --help` should show `--timeout ... (default 10s)`
- `sonos config unset defaultTimeout`, then `sonos --help` should show `--timeout ... (default 15s)`
- `sonos config unset defaultRoom` then run `sonos volume get` (should error and ask for `--name/--ip`)


Pick a room:

- `sonos volume get --name "<room>"`
- `sonos mute get --name "<room>"`
- `sonos volume set --name "<room>" 12`
- `sonos mute on --name "<room>"`
- `sonos mute off --name "<room>"`

Expected:
- Values change immediately and `sonos status` reflects the new values.

### 4) Grouping controls

### Group volume/mute

Create a small temporary group (recommended: join `Pantry` to `Office`) and validate group-wide controls:

- `sonos group join --name Pantry --to Office`
- `sonos group volume get --name Office`
- `sonos group volume set --name Office 18`
- `sonos group mute toggle --name Office` (twice to return to original)
- `sonos group dissolve --name Office` (splits the test group)


Pick a coordinator room and a second room:

- `sonos group join --name "<member>" --to "<coordinator>"`
- `sonos group status` shows member under coordinator
- `sonos group unjoin --name "<member>"`
- `sonos group status` shows member as its own coordinator

Optional:
- `sonos group party --name "<coordinator>"` (joins all visible rooms)
- `sonos group dissolve --name "<coordinator>"` (ungroups all members)
- `sonos group solo --name "<room>"` (ensures it plays by itself)

### 5) Inputs (TV/Line-in)

TV input (soundbars/home theater):
- Ensure the target is the *soundbar* (e.g. `Living Room`) and it is a standalone coordinator:
  - `sonos group solo --name "<soundbar room>"`
- `sonos tv --name "<soundbar room>"`
- `sonos status --name "<soundbar room>"` should show a URI like `x-sonos-htastream:<UUID>:spdif`

Line-in (devices with analog-in, e.g. Sonos Five):
- `sonos linein --name "<room>"` (defaults `--from` to the same room)
- `sonos status --name "<room>"` should show a URI like `x-rincon-stream:<UUID>`

### 6) Spotify playback (no Spotify Web API creds)

This uses Sonos queueing (AVTransport) + Spotify share links.

- `sonos open --name "<room>" "https://open.spotify.com/track/<id>"`
- `sonos open --name "<room>" "https://open.spotify.com/album/<id>"`
- `sonos enqueue --name "<room>" "spotify:track:<id>"`
- `sonos next --name "<room>"`
- `sonos pause --name "<room>"`
- `sonos play --name "<room>"`
- `sonos stop --name "<room>"`

Expected:
- Playback starts, track info updates in `sonos status`

### 7) Queue management

- `sonos queue list --name "<room>"`
- `sonos queue clear --name "<room>"`

Expected:
- List shows items when queue is in use
- Clear empties the queue

### 8) Scenes (grouping + volume presets)

Scenes should only include *visible* rooms (not bonded satellites/subs).

- `sonos scene save __tmp_test`
- `sonos scene apply __tmp_test`
- `sonos scene list`
- `sonos scene delete __tmp_test`

Expected:
- No `soap http 500` errors on systems with home theater / stereo bonded devices.

### 9) Sonos Favorites

- `sonos favorites list --name "<room>" --timeout 10s`
- `sonos favorites open --name "<room>" --index 1`

Expected:
- Lists favorites; plays selected item (if any exist).

### 10) SMAPI (Sonos music services)

SMAPI browses and searches music services. Spotify requires a one-time DeviceLink/AppLink auth flow. Sonos Radio supports browsing and search without linking.

- `sonos smapi services`
- `sonos smapi categories --service "Spotify"`
- `sonos smapi search --service "Spotify" --category tracks "miles davis"`

If auth is required:
- `sonos auth smapi begin --service "Spotify"` (follow the `regUrl` and link code)
- `sonos auth smapi complete --service "Spotify" --code "<linkCode>" --wait 2m`
- Some AppLink services, such as Apple Music, may return a native app URL without a device-link code; verify the command reports that clearly instead of printing empty completion instructions.

Expected:
- Categories show at least `tracks`, `albums`, `artists`, `playlists` for Spotify.
- Search returns results after auth is completed.

### 11) URL streaming proxy

Use a room you can interrupt. The command starts a short-lived local daemon and returns after Sonos accepts the stream.

- `sonos play-url --name "<room>" "https://www.youtube.com/watch?v=-n_rdQIVahw"`
- `sonos play-url --name "<room>" "https://example.com/podcast/episode.mp3"`
- `sonos play-url --name "<room>" --playlist-limit 2 "https://music.youtube.com/playlist?list=PL..."`

Expected:
- Single URLs start playback through a local `http://<local-ip>:<port>/<random>/Sonos%20CLI.mp3` proxy.
- YouTube HLS-only videos play through the `yt-dlp` to `ffmpeg` pipeline instead of failing after the command returns.
- Playlist mode clears the queue, enqueues one local MP3 URL per track, and starts at track 1.
- The proxy exits after EOF or after the idle timeout when playback is abandoned.

### 12) Event watching (manual)

- `sonos watch --name "<room>" --duration 15s` (or omit `--duration` and Ctrl+C)
- Change volume / skip track in another controller/app.

Expected:
- Events stream in (may take a few seconds after the change); stop with Ctrl+C.

### 13) Shell completions

- `sonos completion zsh`
- `sonos completion bash`
- `sonos completion fish`
- `sonos completion powershell`

Expected: prints a completion script to stdout.

## Latest run (example record)

Fill this in when doing an end-to-end run.

- Date: `2025-12-13T17:55:22Z`
- Commit SHA: `0253bd1`
- Network: `192.168.0.0/24`
- Discovery result (rooms found): `Bar, Bedroom, Hallway, Kitchen, Living Room, Master Bathroom, Office, Pantry`
- Notes/issues:
  - Verified: `sonos --version` prints `0.1.27`.
  - Verified: `sonos discover --timeout 6s` finds all expected rooms; `sonos discover --all --format tsv` includes bonded/hidden devices; `sonos discover --format json` prints a JSON array.
  - Verified: Config defaults:
    - `sonos config set defaultRoom Office` makes `sonos volume get` work without `--name`/`--ip`.
    - `sonos config set format tsv` affects default output format; reset to `plain` after.
  - Verified: Spotify playback on Office:
    - `sonos group solo --name Office` isolates `Office` for playback.
    - `sonos open --name Office https://open.spotify.com/album/4o9BvaaFDTBLFxzK70GT1E?...` starts playback.
    - `sonos queue list/play/remove/clear --name Office` works.
  - Verified: Group controls:
    - `sonos group join --name Pantry --to Office`
    - `sonos group volume get/set --name Office`, `sonos group mute toggle --name Office`, `sonos group dissolve --name Office`
  - Verified: Scenes:
    - `sonos scene save/apply/list/delete __tmp_test` works.
  - Verified: Favorites:
    - `sonos favorites list --name Office` and `sonos favorites open --name Office --index 1` work.
  - Verified: SMAPI / Spotify search:
    - `sonos smapi services` and `sonos smapi search --service Spotify --category tracks "miles davis"` work.
    - `sonos smapi search --open --name Office --index 1 "miles davis"` starts playback.
    - `sonos smapi browse --service Spotify --id root` works (drill into returned container ids).
  - Verified: `sonos group unjoin --name Pantry` removes it from the Bar group (restored afterward).
  - Verified: Mute toggle:
    - `sonos mute toggle --name Office` flips mute state and `sonos mute get` reflects it.
  - Verified: Play URI (radio):
    - `sonos play-uri --name Office --radio http://stream.radioparadise.com/mp3-192` starts playback (URI shows `x-rincon-mp3radio://...`).
    - Note: Some public streams may not play (depends on codec/redirects/Sonos support).
  - Verified: Watch:
    - `sonos watch --name Office --duration 6s --format tsv` reports `volume_master` changes when volume is adjusted during the watch window.
    - `sonos watch --name Office --duration 4s --format json` prints one JSON object per event line.
  - Verified: Shell completions:
    - `sonos completion zsh|bash|fish|powershell` prints completion scripts.
  - Verified: Spotify Web API search errors clearly without credentials:
    - `sonos search spotify "miles davis"` prints a “missing SPOTIFY_CLIENT_ID / SPOTIFY_CLIENT_SECRET” error.
  - Verified: JSON output:
    - `sonos --format json discover` prints a JSON array.
    - `sonos --format json queue list --name Office` prints a JSON object with `items`.
  - Verified: `sonos discover --timeout 10ms` now returns a clear error (non-zero exit) when no speakers are found; `--format json` still prints `[]`.
  - Verified: Group party/dissolve:
    - `sonos group party --to Bar` joins all rooms into the Bar group.
    - `sonos group dissolve --name Bar` returns rooms to standalone coordinators.
  - Verified: Enqueue does not start playback:
    - `sonos stop --name Office` then `sonos enqueue --name Office spotify:track:...` keeps `State: STOPPED`.
    - `sonos queue play --name Office 1` starts playback.
  - Verified: Volume boundaries:
    - `sonos volume set --name Office 0` and `sonos volume set --name Office 100` work and reflect in `sonos volume get`.
    - `sonos group volume set --name Office 0|100` works on a temporary `Office+Pantry` group.
  - Restored original state via `sonos --timeout 25s scene apply/delete __restore_continued_testing_2025_12_13_b`.
