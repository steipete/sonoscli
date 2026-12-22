<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-banner-dark.png">
  <img src="docs/assets/readme-banner-light.png" alt="sonoscli: Sonos in your terminal. sonos group party puts the office, den and kitchen into one group.">
</picture>

**sonoscli** controls your Sonos speakers from the terminal. Play, pause, change the volume, group rooms, manage the queue, play Spotify links or YouTube videos, and save whole-home scenes. It talks to the speakers directly over your local network.

[Requirements](#requirements) · [Install](#install--build) · [Documentation](https://sonoscli.sh) · [Changelog](CHANGELOG.md)

## Features

- **Reliable discovery**: SSDP + topology (`ZoneGroupTopology.GetZoneGroupState`) with subnet scan fallback.
- **Coordinator-aware control**: playback targets the group coordinator, and volume and mute target the selected room.
- **Playback controls**: play/pause/stop/next/prev, plus `play-uri`, `linein`, and `tv`.
- **Grouping**: inspect groups, join/unjoin, party mode, dissolve groups, and **solo** a room.
- **Queue**: list/play/remove/clear queue entries.
- **Favorites**: list and play Sonos Favorites by index or title.
- **Scenes**: save/apply presets (grouping + per-room volume/mute).
- **Spotify**:
  - Enqueue/play Spotify share links or canonical `spotify:<type>:<id>` URIs (no Spotify credentials required).
  - Search Spotify via **SMAPI** (Sonos Music API; uses your linked service in Sonos).
  - Optional Spotify Web API search (client credentials) if you want it.
- **YouTube playback** with `play youtube`, a shortcut for streaming one video through the local MP3 proxy.
- **Smart URL streaming**: `play-url` runs a short-lived local MP3 proxy for YouTube, YouTube Music playlists, podcasts, radio streams, SoundCloud-style pages, and other URLs.
- **Live events**: `watch` streams track details and AVTransport and RenderingControl changes, renewing subscriptions and reconnecting after interruptions.
- **Scriptable output**: `--format plain|json|tsv` plus `--debug` tracing.

This is not an official Sonos project.

## Requirements

- Your machine must be on the same network as your Sonos system.
- Speakers must be reachable on TCP port `1400` (e.g. `http://<speaker-ip>:1400/`).

On macOS, the first run may prompt for Local Network access or briefly fail to reach your speakers while permission is pending. Allow access under **System Settings > Privacy & Security > Local Network**.

Spotify:
- Spotify must already be linked in the Sonos app.
- This CLI does not authenticate with Spotify; it enqueues Sonos “Spotify” URIs/metadata.

Spotify search (recommended, no Spotify Web API credentials):
- `sonos smapi search` searches music services, including Sonos Radio without account linking.
- Some services require a one-time DeviceLink/AppLink flow: `sonos auth smapi begin|complete`.

Spotify search via Spotify Web API (optional):
- If you want `sonos search spotify`, you’ll need a Spotify Web API app (client credentials).
  Set `SPOTIFY_CLIENT_ID` and `SPOTIFY_CLIENT_SECRET` (or pass `--client-id/--client-secret`).

Install `yt-dlp` and `ffmpeg` for `sonos play youtube` and for YouTube playback through `sonos play-url`. Your machine downloads the media with `yt-dlp` and serves an MP3 stream to Sonos.

YouTube Music account browsing is separate from playback control. Google may
reject `sonos auth smapi begin` or `sonos auth smapi complete` with
`--service "YouTube Music"` and HTTP 403
because the caller lacks a registered API client identity. Reauthorizing the
account in the Sonos app does not supply that identity to sonoscli. Music started
in the app can still be inspected and controlled with `status`, `play`, `pause`,
`next`, and queue commands.

For a playable public YouTube or YouTube Music URL, try the URL-streaming path
instead (requires `yt-dlp` and `ffmpeg`; this is not SMAPI account browsing):

```bash
sonos play youtube --name "Kitchen" "https://www.youtube.com/watch?v=<video-id>"
```

The computer running the proxy must remain on and reachable by the speaker while
playing. This starts playback in the target room and checks whether the speaker
starts playing.

Smart URL streaming:
- Install `yt-dlp` and `ffmpeg` for `sonos play-url`.
- `play-url` resolves common media pages, pipes `yt-dlp` sources into `ffmpeg`, transcodes to a local MP3 stream, sends the resolved title/provider to Sonos metadata, and exits the proxy when playback ends or goes idle.
- `play-url` checks startup for up to 50 seconds. The proxy can send a silent lead-in while it waits for source audio. If the speaker stops before audio starts, the error includes the daemon log path. [Startup details](docs/commands/sonos-play-url.md#startup)
- On Unix, the proxy runs in its own session so playback can continue after you close the terminal. If Sonos rejects playback setup or playlist queueing, `play-url` stops the proxy immediately.
- Unambiguous YouTube / YouTube Music playlist URLs (`?list=…` without `?v=…`) are auto-detected and enqueued track-by-track. Use `--playlist`, `--no-playlist`, and `--playlist-limit` to control playlist handling.

## Install / build

Install (Homebrew, single line):

```bash
brew install steipete/tap/sonoscli
```

This installs the `sonos` binary.

Upgrade later:

```bash
brew upgrade steipete/tap/sonoscli
```

Install from source (Go):

```bash
go install github.com/steipete/sonoscli/cmd/sonos@latest
sonos --version
```

Build a local binary:

```bash
go build -o sonos ./cmd/sonos
./sonos --version
./sonos --help
```

Docker:

```bash
docker build -t sonoscli .
docker run --rm --network host -v "$PWD/.sonoscli:/data" sonoscli discover
```

Linux containers need `--network host` for SSDP/UPnP discovery. The image includes `ffmpeg`, `yt-dlp`, and `curl`.

## Quick start

Note: if you installed via Homebrew or `go install`, replace `./sonos` with `sonos`.

Discover speakers:

```bash
./sonos discover
./sonos discover --format json
./sonos discover --all # include invisible/bonded devices (advanced)
```

In `--format tsv` output, `discover` and `group status` replace tabs and line breaks inside fields with spaces. JSON preserves the original field values.

Show status (text or JSON):

```bash
./sonos status --name "Kitchen"
./sonos now --name "Kitchen"
./sonos status --name "Kitchen" --format json
```

Playback:

```bash
./sonos play --name "Kitchen"
./sonos pause --name "Kitchen"
./sonos stop --name "Kitchen"
./sonos next --name "Kitchen"
./sonos prev --name "Kitchen"
```

Watch live events (track/volume changes):

```bash
./sonos watch --name "Kitchen"
./sonos watch --name "Kitchen" --format json
./sonos watch --name "Kitchen" --format tsv
```

Note: this starts a local callback server for UPnP events; your OS firewall may prompt to allow incoming connections.

## Command overview

Run `sonos --help` for the full list. Most commonly used:

- Discovery & status: `discover`, `status`/`now`, `watch`
- Playback: `play`, `pause`, `stop`, `next`, `prev`, `open`, `enqueue`, `play-url`, `play-uri`, `linein`, `tv`
- Grouping: `group status`, `group join`, `group unjoin`, `group solo`, `group party`, `group dissolve`
- Queue: `queue list`, `queue play`, `queue remove`, `queue clear`
- Favorites: `favorites list`, `favorites open`
- Scenes: `scene save`, `scene apply`, `scene list`, `scene delete`
- Spotify search: `smapi search` (recommended), optional `search spotify` (Spotify Web API)

## Queue

List the queue:

```bash
./sonos queue list --name "Kitchen"
./sonos queue list --name "Kitchen" --format json
```

Play or remove a queue entry (positions are 1-based):

```bash
./sonos queue play --name "Kitchen" 1
./sonos queue remove --name "Kitchen" 3
```

Clear the queue:

```bash
./sonos queue clear --name "Kitchen"
```

## Scenes (presets)

Save a scene (grouping + per-room volume/mute):

```bash
./sonos scene save "Evening"
```

Apply a scene later:

```bash
./sonos scene apply "Evening"
```

Apply leaves groups as needed, restores volume and mute, then joins the saved groups. To apply just one saved room, use `./sonos scene apply "Evening" --only "Kitchen"`.
See [Scenes](docs/scenes.md) for how single-room apply handles grouping.

List / delete scenes:

```bash
./sonos scene list
./sonos scene delete "Evening"
```

Scenes live in `scenes.json` in your [sonoscli config directory](#config-defaults).
If a speaker fails to report its volume or mute state, the save fails and preserves the previous scene file.

## Favorites

List Sonos Favorites:

```bash
./sonos favorites list --name "Kitchen"
./sonos favorites list --name "Kitchen" --format json
```

Play by index (from the list):

```bash
./sonos favorites open --name "Kitchen" --index 1
```

Or play by title (case-insensitive exact match):

```bash
./sonos favorites open --name "Kitchen" "BBC Radio 6 Music"
```

## Other sources

Play an arbitrary URI:

```bash
./sonos play-uri --name "Kitchen" "https://example.com/stream.mp3"
```

Play a URL through the Sonos-safe local proxy (requires `ffmpeg`; `yt-dlp` for YouTube and media pages):

```bash
./sonos play-url --name "Kitchen" "https://www.youtube.com/watch?v=-n_rdQIVahw"
./sonos play-url --name "Kitchen" "https://music.youtube.com/playlist?list=PL..."
./sonos play-url --name "Kitchen" --playlist-limit 10 "https://music.youtube.com/playlist?list=PL..."
./sonos play-url --name "Kitchen" "https://example.com/podcast/episode.mp3"
```

Force radio-style playback (useful for station-like streams):

```bash
./sonos play-uri --name "Kitchen" --radio --title "My Stream" "https://example.com/live.mp3"
```

Switch to line-in (optionally from another speaker):

```bash
./sonos linein --name "Kitchen" --from "Living Room"
```

Switch to TV input (soundbar):

```bash
./sonos tv --name "Living Room"
```

## Grouping

Show current groups:

```bash
./sonos group status
./sonos group status --all # include invisible/bonded devices (advanced)
```

Join `Bedroom` into `Living Room`’s group:

```bash
./sonos group join --name "Bedroom" --to "Living Room"
```

Room targeting accepts unique substrings and lists candidates when a name is ambiguous:

```bash
./sonos group join --name "Off" --to "Bar"     # "Office" joins "Bar"
./sonos group join --name "Bed" --to "Liv"     # "Bedroom" joins "Living Room"
```

Ungroup a speaker (make it standalone):

```bash
./sonos group unjoin --name "Bedroom"
```

Solo a speaker (ungroup its current group so it plays alone):

```bash
./sonos group solo --name "Office"
```

Party mode (join all visible speakers to a target group):

```bash
./sonos group party --to "Bar"
```

Dissolve a group (ungroup all members of the group):

```bash
./sonos group dissolve --name "Living Room"
```

Ungroup Office and play on Office only:

```bash
./sonos group solo --name "Office"
./sonos open --name "Office" "https://open.spotify.com/album/<id>"
```

Re-join a speaker back into another group:

```bash
./sonos group join --name "Office" --to "Bar"
```

Group volume / mute (affects the whole group):

```bash
./sonos group volume get --name "Living Room"
./sonos group volume set --name "Living Room" 25

./sonos group mute get --name "Living Room"
./sonos group mute toggle --name "Living Room"
```

Volume / mute:

```bash
./sonos volume get --name "Kitchen"
./sonos volume set --name "Kitchen" 25

./sonos mute get --name "Kitchen"
./sonos mute toggle --name "Kitchen"
```

## Targeting and groups

Omit an option to use its default. An explicit room, source, destination or scene filter must have a value. In particular, `scene apply Evening --only "$room"` stops before contacting any speakers if the variable is blank. Use `config unset defaultRoom` to clear a saved room.

Use `--name "Kitchen"` to select a visible room by exact name, case-insensitive name, or unique case-insensitive substring. If you know the speaker's IP, use `--ip 192.168.0.250` to skip discovery.

Playback, queue, favorites, and status use the *group coordinator*. `volume` and `mute` act on the selected room, even when it is grouped. Use `group volume` and `group mute` to change the whole group.

## Spotify

Search via Sonos (SMAPI; no Spotify Web API credentials):

```bash
./sonos smapi services
./sonos smapi categories --service "Spotify"
./sonos smapi browse --service "Spotify" --id root
./sonos auth smapi begin --service "Spotify"
# open the printed URL in a browser, link your account, then:
./sonos auth smapi complete --service "Spotify" --code "<linkCode>" --wait 5m

./sonos smapi search --service "Spotify" --category tracks "gareth emery"
./sonos smapi search --service "Spotify" --category tracks --open --name "Office" "gareth emery"
```

Some AppLink services only return a native app authentication URL and no device-link code. In that case, `auth smapi begin` prints the app URL and notes that `sonoscli` cannot complete token storage automatically.

Play from a search query (shortcut for SMAPI search + open):

```bash
./sonos play spotify --name "Office" "gareth emery"
./sonos play spotify --name "Office" --category albums "gareth emery"
```

SMAPI tokens live in `smapi_tokens.json` in your [sonoscli config directory](#config-defaults). When a service supplies refreshed credentials, `sonoscli` saves them before retrying the request once.

Search via Spotify Web API (prints playable URIs):

```bash
export SPOTIFY_CLIENT_ID="..."
export SPOTIFY_CLIENT_SECRET="..."

./sonos search spotify --type track --limit 5 "daft punk harder better"
./sonos search spotify --type playlist "focus"
```

Open the first search result directly on Sonos:

```bash
./sonos search spotify --open --name "Kitchen" "miles davis so what"
```

Enqueue + play:

```bash
./sonos open --name "Kitchen" spotify:track:6NmXV4o6bmp704aPGyTVVG
./sonos open --name "Kitchen" https://open.spotify.com/track/6NmXV4o6bmp704aPGyTVVG
```

Enqueue only:

```bash
./sonos enqueue --name "Kitchen" spotify:playlist:37i9dQZF1DXcBWIGoYBM5M
```

Notes:
- The enqueue implementation tries Spotify Sonos service numbers `2311` and `3079` for compatibility.
- Use `--title` to override the queue display title for some entries.

## Dev workflow

### Makefile

```bash
make fmt
make test
make build
make lint
```

`make fmt` and `make lint` require `golangci-lint`:

```bash
brew install golangci-lint
# or:
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
```

### pnpm helper scripts

`package.json` wraps the Makefile targets, so `pnpm` works too (no Node dependencies required):

```bash
pnpm build
pnpm test
pnpm format
pnpm lint

pnpm sonos -- discover
pnpm sonos -- status --name "Kitchen"
pnpm sonos -- open --name "Kitchen" spotify:track:6NmXV4o6bmp704aPGyTVVG
pnpm sonos -- search spotify "miles davis so what"
pnpm sonos -- group status
pnpm sonos -- queue list --name "Kitchen"
```

Run `make ci` for lint, formatting, vet, coverage, and race tests. CI also tests the Go 1.26 minimum.

## Global flags

- `--ip <ip>`: target by IP
- `--name <name>`: target by speaker name (defaults to `sonos config defaultRoom` if set)
- `--timeout <duration>`: discovery/network timeout (default `15s`, configurable with `sonos config set defaultTimeout 10s`)
- `--format plain|json|tsv`: output format (defaults to `sonos config format` if set)
- `--json`: deprecated alias for `--format json`
- `--debug`: enable detailed trace logs (SSDP/topology/SOAP timings)

## Config (defaults)

Persist small local defaults so repeated commands stay terse:

```bash
./sonos config get
./sonos config set defaultRoom "Office"
./sonos config set defaultTimeout 10s
./sonos config set format json
./sonos config unset defaultRoom
```

Supported keys:

- `defaultRoom`: room used when `--name` / `--ip` is omitted.
- `defaultTimeout`: discovery/network timeout used when `--timeout` is omitted. The built-in default is `15s`.
- `format`: default output format (`plain`, `json`, or `tsv`).

Snake-case aliases (`default_room`, `default_timeout`) are accepted too.

`sonos config path` prints the path to `config.json`. The directory defaults to `~/Library/Application Support/sonoscli` on macOS, `~/.config/sonoscli` on Linux, and `%AppData%\sonoscli` on Windows. Linux honors `XDG_CONFIG_HOME`.

## Troubleshooting

- A config parse error names the local JSON file to repair.
- `discover` is empty:
  - If SSDP yields no usable topology, `sonoscli` scans local IPv4 subnets for port `1400` and asks the first speaker it finds for topology. Each scan stays within the interface subnet and covers at most a /24.
  - Ensure Wi‑Fi client isolation is off and you’re on the same LAN/subnet.
- Discovery is slow or flaky:
  - The default timeout is `15s`. Use `sonos config set defaultTimeout 20s` to make a longer timeout sticky, or pass `--timeout 5s` in scripts that should fail fast.
  - Run `sonos --debug discover` to see whether SSDP multicast is timing out and whether topology calls are slow.
- Discovery / SOAP calls hang or time out on your network:
  - `sonoscli` can retry local HTTP/SOAP timeouts via `curl`, bypassing proxy settings. It retries reads and requests that timed out before sending. If a command may have reached the speaker, the error says the action may have been applied. Check the speaker state before trying again.
- Commands fail with UPnP/SOAP errors:
  - Verify you can reach `http://<speaker-ip>:1400/` from this machine.
  - Try targeting by `--name` (it resolves the coordinator).
- Spotify enqueue fails:
  - Confirm Spotify is linked and playable in the Sonos app.
  - Some systems behave differently per firmware/service configuration.

## Inspiration / references

This project was informed by the Sonos control ecosystem and the SoCo Python library:

```text
https://github.com/SoCo/SoCo
```

## How it works

See [`docs/architecture.md`](docs/architecture.md).

## License

MIT License. See [`LICENSE`](LICENSE).
