# Changelog

## [Unreleased]

## [0.4.4] - 2026-12-22

**Highlights:** `scene apply <name> --only ""` applied the scene to every saved room, and an empty `--ip` sent changes to the default room. Both commands now stop before contacting any speaker.

### Fixed
- Reject blank room and source selectors before contacting speakers, so an empty `--only` cannot apply a whole scene and an empty `--ip` cannot change the default room.
- Reject blank service, search and file selectors and preserve the saved default room when `config set defaultRoom` receives a blank value.

## [0.4.3] - 2026-12-21

**Highlights:** Long playlists queue completely, and stopping `play-url` early no longer leaves a stream proxy running. Much of the code was rebuilt with fewer lines and the same behavior.

### Changed
- `mute on` and `mute off` report the new state in JSON output, as `group mute` already does.
- Interrupted commands exit with status 130 and print no error. `watch` still exits with 0.

### Fixed
- `play-url` queues playlists of any length. Queueing stopped with an error after 60 seconds, when the old queue was already gone.
- Ctrl+C while `play-url` or `play youtube` is starting also stops the stream proxy, which used to keep running in the background.

## [0.4.2] - 2026-12-21

**Highlights:** Room names with tabs or line breaks no longer shift columns or split rows in TSV output.

### Fixed
- Keep one TSV row per room in `discover` and `group status` when a name contains tabs or line breaks.

## [0.4.1] - 2026-12-17

**Highlights:** The Sonos Radio shortcuts in your favorites play, and TuneIn search finds stations again.

### Added
- `favorites open` plays favorites that are radio folders, such as the Sonos Radio shortcuts "Trending Now" and "Discover Sonos Radio". It starts the first station; `--item N` picks another.
- Sonos Radio can be searched without linking an account.

### Changed
- TuneIn search categories come from the service: `stations` and `podcasts`. The old `shows` and `hosts` never returned a result.

### Fixed
- TuneIn search finds stations again, and linking "TuneIn (New)" starts. Arguments were sent in alphabetical order, which these services ignore or reject.
- `smapi search --open` and `smapi browse --open` play radio stations directly and leave the queue alone. `--enqueue` refuses a station instead of sending it to a queue that cannot hold it.

## [0.4.0] - 2026-12-11

**Highlights:** Volume and mute finally act on the room you name, named commands answer in about a tenth of a second instead of two, YouTube plays again, and applying a scene no longer stops the music.

### Changed
- `volume` and `mute` act on the named room, as documented, instead of the coordinator of its group. JSON output adds `speakerIP`. Use `group volume` and `group mute` for the whole group.
- Named commands use the first speaker that gives a good answer instead of waiting for every speaker, and `status` reads its values in parallel.
- `--name` accepts a unique part of a room name in every command, not only in `group`.
- `play youtube` uses the same local stream proxy as `play-url`, because YouTube no longer serves the direct URLs it used to hand to the speaker. It now needs `ffmpeg`; `--radio` is deprecated and has no effect.
- `play-url` and `play youtube` wait until real audio reaches the speaker and report its state in JSON. If none arrives they fail and name the log file.
- Prefer Go 1.27.5 for source, CI, Docker and release builds while keeping Go 1.26 as the minimum.

### Fixed
- YouTube videos and playlists play again. `play-url` repeated a slow lookup for every connection until the speaker gave up, yet reported success, and playlists stopped at the second track. The lookup now happens once, one track ahead, and the speaker receives silence while a slow source starts.
- `scene apply` changes only the groups that differ, so applying a scene no longer interrupts rooms that are already right. `scene apply --only` keeps or restores the room's saved group instead of kicking it out. Volume and mute are set before a room joins a playing group. Thanks @SebTardif.
- `watch` reports the track, artist, album, URI and duration, which were silently dropped, adds `nowPlaying` to JSON events, and renews its subscriptions instead of going silent when they expire.
- Commands right after a group change act on the new group. Other speakers can report the old one for several seconds, so each room is now asked about its own group.
- Discovery no longer fails when the first network packet is refused, for example right after installation on macOS or with some VPNs, and it ignores outdated speaker lists kept by unbonded subs.
- The subnet scan respects the interface's network mask and skips point-to-point links.
- Commands that timed out are not sent twice, so a track is no longer queued or skipped twice.
- `status` reports an unreachable speaker instead of printing empty values and volume 0.
- `volume set` rejects values outside 0-100 instead of turning 200 into 100.
- A missing volume or mute value is an error instead of 0 or off, so `scene save` cannot store silence by accident.
- `group`, `linein` and `tv` honour `--ip` without running discovery.
- `group status` prints groups and rooms in a stable order, omits groups without a visible room, and never prints `null` members in JSON.
- `smapi` listings honour `--format tsv`, and tabs or line breaks inside values no longer break a TSV row.
- SMAPI token refreshes without a private key are accepted, and a failed save is reported.
- Room names with spaces complete correctly in bash, zsh and fish.
- A damaged config file is reported by name. Every command used to exit without any message.
- Each `play-url` launch has its own settings and an unguessable stream address, its daemon stops when the speaker rejects the stream, and closing the terminal no longer stops playback.
- Spotify Web API search skips the empty rows Spotify returns for playlists.
- Documentation: correct `jq` examples, config file locations and SMAPI linking steps.

## [0.3.6] - 2026-11-15

**Highlights:** Protect saved scenes when speaker reads fail, honor explicit speaker IPs, and prevent playback from starting at an unrelated queue position.

### Fixed
- Preserve saved scenes on failed volume/mute reads and report grouping or audio-setting failures when applying scenes. Thanks @SebTardif.
- Report missing queue positions after enqueueing without starting unrelated playback; explain how to recover without enqueueing twice. Thanks @SebTardif.
- Honor explicit speaker IPs when saving and applying scenes.

### Changed
- Use Go 1.27.4 for build, CI, Docker and release tooling while retaining Go 1.26 compatibility; update pflag to 1.1.0.

## [0.3.5] - 2026-10-23

**Highlights:** Fix the reachable crypto/x509 vulnerability GO-2026-6809 with Go 1.27.3, explain SMAPI API-client identity rejections, and correctly label initial watch events.

### Fixed
- Explain SMAPI API-client identity rejections and suggest supported playback alternatives without exposing service response bodies. Thanks @DonnieFi.
- Label initial `watch` notifications with the correct service even when they arrive before subscription setup finishes.

### Changed
- Prefer Go 1.27.3 for source, CI, Docker, and release builds to fix reachable standard-library vulnerabilities while retaining Go 1.26 compatibility; refresh lint tooling, the Dockerfile frontend, and pinned documentation workflow actions.
- Allow release workflow dry runs to build and verify the current version without creating tags or publishing a release.

## [0.3.4] - 2026-07-17

### Highlights
- Pocket Casts and other SMAPI services that return token-only credentials can now finish authentication and stay signed in.
- Source builds, CI, releases, and Docker now use current supported Go, Python, and GitHub Actions toolchains.

### Fixed
- SMAPI authentication now accepts a valid auth token without an optional refresh key while still rejecting empty auth tokens. Thanks @stateanomaly.
- Parallel CLI tests no longer intermittently fail with Linux `ETXTBSY` errors when creating fake `yt-dlp` executables.

### Changed
- Development, CI, and source installs now require Go 1.26.
- Docker images now use Python 3.14; CI, docs, and release workflows use the latest stable setup actions.
- Release automation now checks Homebrew tap completion at a lower request rate.

## [0.3.3] - 2026-07-01

### Changed
- Docker and release builds now use supported Go 1.26 toolchains, with current stable GoReleaser and lint workflow dependencies.

## [0.3.2] - 2026-06-10

### Added
- Docker: add a local image with bundled `ffmpeg`, `yt-dlp`, and CI smoke coverage.
- Release archives now include a macOS universal binary while preserving the legacy `darwin_amd64` and `darwin_arm64` asset names. Thanks @streeter.

## [0.3.1] - 2026-05-10

### Added
- `sonos config set defaultTimeout <duration>` now persists the default discovery/network timeout. Snake-case aliases (`default_timeout`, `default_room`) are accepted for config keys.

### Changed
- The default discovery/network timeout is now 15 seconds, making room discovery more reliable on slower Wi-Fi and sleepy speakers.
- `sonos play-url` now sends the resolved source title in Sonos metadata instead of always showing `Sonos CLI`.

## [0.3.0] - 2026-05-08

### Added
- `sonos play-url` now plays YouTube / YouTube Music playlist URLs in addition to single tracks. A YouTube `?list=…` URL with no video id is auto-detected as a playlist; the command enumerates every item, starts one local stream proxy that exposes one HTTP path per track, and replaces the speaker's queue with the resolved track URLs (clear → `AddURIToQueue` × N → play from track 1). `--playlist` / `--no-playlist` override the auto-detection on ambiguous watch+playlist URLs, and `--playlist` can force other `yt-dlp` playlist pages when `yt-dlp` reports usable item URLs. `--playlist-limit N` caps how many items are enqueued. Thanks @bgrgicak.
- `sonos play youtube` now resolves YouTube URLs with `yt-dlp` and plays the direct audio stream on Sonos.
- `sonos play-url` now starts a short-lived local stream proxy for YouTube, podcasts, radio streams, and other URLs, with `Sonos CLI` ICY metadata and automatic idle/EOF exit.

### Fixed
- `sonos play-url` now plays YouTube videos that only expose HLS audio formats (e.g. live/DVR-style or music recordings without progressive `itag 140`). The proxy now pipes `yt-dlp` directly into `ffmpeg` for `yt-dlp` sources, so YouTube's HLS segments are decoded by `yt-dlp`'s `hlsnative` downloader instead of `ffmpeg`'s HLS demuxer (which rejects YouTube's mismatched segment extensions). Thanks @bgrgicak.
- `sonos favorites open` now plays container favorites such as service-side albums and playlists by replacing the queue and starting at the first enqueued track. Thanks @bgrgicak.
- `sonos smapi search|browse --open/--enqueue` now uses SoCo-compatible AppLink queue metadata for generic non-Spotify services such as QQ Music and NetEase Cloud Music. Thanks @huacius.

### Changed
- CI now runs coverage with atomic counters, enforces a stricter whole-repo coverage floor, and enforces an 85% coverage floor for the new stream proxy package.
- Go linting now enables stricter correctness linters for response-body handling, error wrapping, nil-error mistakes, wasted assignments, and standard-library constant usage.

## [0.2.0] - 2026-05-06

### Added
- Release automation now publishes GoReleaser builds from tags and can backfill an existing tag.
- Release artifacts now include Linux arm64 and Windows arm64 builds.
- Release automation now dispatches the Homebrew tap updater after publishing, using the GoReleaser macOS arm64 archive name.

### Fixed
- Spotify track/episode enqueue now tries Sonos `sid`/`sn` queue URIs before legacy forms, improving compatibility with speakers that reject the older track URI shape. Thanks @WinnCook.
- `sonos smapi search|browse --open/--enqueue` can now enqueue non-Spotify SMAPI items using the generic Sonos queue path instead of rejecting them as unsupported Spotify refs.
- SMAPI AppLink auth requests now include the client metadata expected by AppLink services such as QQ Music.
- SMAPI AppLink auth now reports native app authentication URLs instead of printing empty link instructions for services such as Apple Music that do not return a device-link code.

### Changed
- GitHub Actions workflows now use the Node 24 based official checkout/setup-go actions.

## [0.1.1] - 2025-12-14

### Added
- `--name` flag shell completion suggests discovered speaker names (with a short-lived cache). Thanks @javisoto.

### Fixed
- `--name` completion now falls back to the on-disk cache if discovery fails (even if the cache is slightly stale).

## [0.1.0] - 2025-12-13

### Added
- `sonos discover`:
  - SSDP M-SEARCH discovery (fast path).
  - Topology discovery via `ZoneGroupTopology.GetZoneGroupState` (reliable path; finds all rooms).
  - Fallback subnet scan (checks port `1400`, verifies `device_description.xml`) for networks where SSDP is blocked/unreliable.
  - Curl-based HTTP/SOAP retry for private LAN endpoints when Go's HTTP stack times out (workaround for some Sonos/network keep-alive quirks).
  - `--timeout` bounds the overall discovery operation; `--all` includes invisible/bonded devices.
- Output formats:
  - Global `--format plain|json|tsv` flag (and deprecated `--json` alias for `--format json`).
  - Consistent JSON output shape for action commands (`{ ok, action, ... }`).
- Coordinator-aware targeting via `--name` / `--ip` (commands sent to the group coordinator when possible).
- `sonos status` (and `sonos now` alias) showing transport/position + volume/mute, plus parsed DIDL `TrackMetaData` when available (`Title`, `Artist`, `Album`, `AlbumArt`).
- Transport controls: `sonos play`, `pause`, `stop`, `next`, `prev`.
- Volume controls: `sonos volume get|set`.
- Mute controls: `sonos mute get|on|off|toggle`.
- Grouping:
  - `sonos group status` (coordinators + members; `--all` to include invisible/bonded devices).
  - `sonos group join --name "<Room>" --to "<RoomOrIP>"`, `sonos group unjoin --name "<Room>"`.
  - `sonos group party --to "<RoomOrIP>"` to join all visible speakers to a target group.
  - `sonos group dissolve --name "<Room>"` to ungroup every member of a group (coordinator last).
  - `sonos group solo --name "<Room>"` to isolate a single room for playback.
  - Group audio controls via `GroupRenderingControl`:
    - `sonos group volume get|set --name "<Room>"`
    - `sonos group mute get|on|off|toggle --name "<Room>"`
- Queue management:
  - `sonos queue list --name "<Room>" [--start N] [--limit N]`
  - `sonos queue play --name "<Room>" <pos>` (1-based)
  - `sonos queue remove --name "<Room>" <pos>` (1-based)
  - `sonos queue clear --name "<Room>"`
- Sonos Favorites:
  - `sonos favorites list --name "<Room>" [--start N] [--limit N]`
  - `sonos favorites open --name "<Room>" --index <N>` or `sonos favorites open --name "<Room>" "<title>"`
- Scenes (presets) stored under your user config directory:
  - `sonos scene save <name>`: captures grouping + per-room volume/mute
  - `sonos scene apply <name>`: restores grouping + per-room volume/mute
  - `sonos scene list`, `sonos scene delete <name>`
- Extra music sources:
  - `sonos play-uri --name "<Room>" "<uri>" [--title "..."] [--radio]`
  - `sonos linein --name "<Room>" [--from "<RoomWithLineIn>"]`
  - `sonos tv --name "<Room>"`
- Spotify playback on Sonos:
  - `sonos enqueue <spotify-uri-or-link>` (does not start playback)
  - `sonos open <spotify-uri-or-link>` (enqueue + start playback)
  - Accepts `spotify:<type>:<id>` and common `open.spotify.com/...` share URLs.
  - Tries Sonos Spotify service numbers `2311` and `3079`.
- Spotify Web API search (requires client credentials):
  - `sonos search spotify "<query>"` prints playable `spotify:<type>:<id>` URIs.
  - Supports `--type track|album|playlist|show|episode`, `--limit`, optional `--market`.
  - Optional `--open` / `--enqueue` to immediately play/enqueue a selected result on Sonos (`--index`).
  - Credentials via `SPOTIFY_CLIENT_ID` / `SPOTIFY_CLIENT_SECRET` or `--client-id` / `--client-secret`.
- Sonos music services (SMAPI):
  - `sonos smapi services` to list available services and auth types.
  - `sonos smapi categories --service "Spotify"` to list available search categories for a service.
  - `sonos smapi browse --service "Spotify" --id root` to browse containers via SMAPI `getMetadata`.
  - `sonos smapi search --service "Spotify" --category tracks "<query>"` to print canonical Spotify URIs (e.g. `spotify:track:...`).
  - Optional `--open/--enqueue` to immediately play/enqueue a selected search result on a target speaker (`--name/--ip`, `--index`).
  - `sonos play spotify --name "<Room>" "<query>"` to search via SMAPI and play the top result (no Spotify Web API creds).
- Authentication helpers:
  - `sonos auth smapi begin|complete --service "Spotify"` for DeviceLink/AppLink linking.
  - Backwards-compatible: `sonos smapi auth ...` still works but is hidden from help output.
  - Local SMAPI token store under your user config dir (`~/.config/sonoscli/smapi_tokens.json`, mode `0600`).
- Event watching:
  - `sonos watch --name "<Room>"` subscribes to `AVTransport` + `RenderingControl` and prints live updates (`--format json|tsv`).
- Local CLI defaults:
  - `sonos config set defaultRoom "Office"` to make `--name` optional for commands that require a target.
  - `sonos config set format json` to default `--format`.
  - Stored under your user config dir (e.g. `~/.config/sonoscli/config.json`, mode `0600`).
- Diagnostics:
  - `--debug` enables detailed trace logs for SSDP discovery, topology queries, and SOAP calls.
- Developer tooling:
  - `Makefile` targets: `fmt`, `fmt-check`, `test`, `build`, `lint`, `ci`
  - `.golangci.yml` for `golangci-lint`
  - `package.json` pnpm helper scripts: `pnpm sonos`, `pnpm build`, `pnpm test`, `pnpm format`, `pnpm lint`
  - GitHub Actions CI (format check, `go vet`, tests with coverage floor, `golangci-lint`)
  - `.gitignore` includes macOS `.DS_Store`, pnpm/node artifacts, and common Go build outputs.
- Docs: `docs/spec.md` documenting the CLI design and feature set; `docs/testing.md` manual test plan and run log.

### Changed
- `sonos group status` hides invisible/bonded devices by default (use `--all` to include them).
- `sonos auth smapi complete --wait ...` prints progress while waiting (so it doesn’t look hung).
- `sonos discover` now returns a non-zero exit status when no speakers are found in non-JSON output modes (instead of silently printing nothing).

### Fixed
- Speaker name resolution prefers visible rooms over invisible/bonded devices when names collide (common with home-theater surrounds), fixing commands like `sonos group solo --name "Living Room"` selecting the wrong device.
- `sonos scene save/apply` ignores invisible/bonded devices (satellites, subs, etc.), preventing `soap http 500` failures on systems with home theater/stereo setups.
- `sonos smapi categories` correctly detects nested `<SearchCategories>` in modern presentation maps (e.g. Spotify).
- Reduced timeouts/hangs for topology/device-description calls on some systems by disabling HTTP keep-alives for Sonos requests (and bypassing proxy env vars for private IPs).
- `sonos auth smapi complete --wait <duration>` polls for account-link completion (handles Spotify `NOT_LINKED_RETRY`).
- `sonos prev` restarts the current track (seek to `0:00:00`) when the source rejects `Previous` (UPnP `701`/`711`), instead of failing.
- `sonos stop` is treated as a no-op when the source rejects stop with UPnP `701` (e.g. TV input).
