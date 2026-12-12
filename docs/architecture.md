---
title: Architecture
description: How sonoscli is organized — packages, command flow, coordinator resolution, and the SOAP client.
---

# Architecture

`sonoscli` is a small Go binary that speaks Sonos's UPnP/SOAP dialect over the LAN. It is built from a handful of packages that you can read in one sitting.

## Package layout

```
cmd/sonos/                 # main entrypoint (just calls into internal/cli)
internal/cli/              # Cobra commands, flag plumbing, output formatting
internal/sonos/            # SOAP client, SSDP, topology, AVTransport, ContentDirectory, RenderingControl
internal/spotify/          # Optional Spotify Web API client (client credentials only)
internal/streamproxy/      # Short-lived local MP3 proxy for play-url
internal/ytdlp/            # Shared yt-dlp resolution, playlist enumeration, and download commands
internal/jsonfile/         # Shared JSON reads and atomic file replacement
internal/scenes/           # Scene snapshots and storage
internal/appconfig/        # Local config file (~/.config/sonoscli/config.json)
```

## Command flow

Commands that need a speaker follow the same targeting path:

1. **Parse flags** with Cobra and validate command arguments before making network calls.
2. **Get topology.** With `--ip`, query that speaker directly. Otherwise, discover topology and resolve `--name` against visible rooms by exact name, case-insensitive name, or unique case-insensitive substring.
3. **Choose the SOAP endpoint.** Playback, queue, favorites, and status use the room's group coordinator. Room volume and mute use the room's own address. Group volume and mute use the coordinator. With `--ip`, transport commands can still use the supplied address if topology is unavailable.
4. **Issue SOAP** to the appropriate UPnP service on the selected speaker.
5. **Format output** according to `--format plain|json|tsv`.

## Topology is the source of truth

`ZoneGroupTopology.GetZoneGroupState` returns groups, coordinators, rooms, and bonded satellites. Discovery queries SSDP responders concurrently and prefers the member set agreed on by multiple speakers. A named command can use an exact or case-insensitive match from a visible responder as soon as it arrives.

Commands obtain a fresh topology each time they run. Only room names for shell completion are cached. Invisible and bonded devices are omitted from discovery and group status by default. Use `--all` to include them.

See [Discovery](discovery.md) for the SSDP details.

## SOAP client

`internal/sonos` ships a minimal SOAP client that:

- Formats request envelopes for `urn:schemas-upnp-org:service:*` actions.
- Sends them with the right `SOAPAction` header.
- Uses HTTP tracing to decide whether a timed-out mutation can be replayed via curl. Reads can use the fallback after sending.
- Parses response envelopes into Go structs per action.
- Surfaces UPnP fault codes as Go errors.

Only the actions actually needed by the CLI are wired up. Adding a new action is mostly schema plumbing.

## Eventing

`sonos watch` uses UPnP eventing (GENA): it starts a small HTTP server, sends `SUBSCRIBE` requests for `AVTransport` and `RenderingControl`, and re-renders state changes as they stream in. The callback URL must be reachable from the speaker, which is why your firewall may prompt on first run.

## Stream proxy

`sonos play-url` starts a detached local daemon for web audio. The foreground command resolves the target speaker, chooses a LAN-reachable local IP, and writes a private config file unique to that launch. It removes the file after the tokenized health check confirms readiness or startup fails. Once ready, it points Sonos at the generated `http://<local-ip>:<port>/...mp3` URL.

The daemon keeps Sonos on a simple MP3 stream while your machine handles the messy side:

- direct media URLs go through `ffmpeg`;
- YouTube and other media pages use `yt-dlp` when needed;
- HLS-only YouTube formats are downloaded by `yt-dlp` and piped into `ffmpeg`;
- YouTube / YouTube Music playlists expose one local MP3 path per track, then queue those paths with Sonos metadata.

The proxy exits after EOF or an idle timeout. On Unix, it runs in a separate session to survive terminal closure. The foreground command stops it if setting up playback or queueing tracks fails.

## Output

Three machine modes plus a human mode:

- `plain` — the default; tuned for terminals.
- `json` — stable shape; suitable for `jq` and dashboards.
- `tsv` — easy `cut`/`awk`-able row format.

Errors always go to stderr with a non-zero exit code. `--debug` adds a structured trace including SOAP requests and responses, redacted where appropriate.

## Configuration

Local defaults live at `~/.config/sonoscli/config.json` (or the platform equivalent). The file is small on purpose — `sonos config get|set|unset|path` is the only supported way to write it.

## Scenes

Scenes are stored as JSON next to the config:

- Capture: walk the topology, snapshot each visible zone's coordinator, members, volume, and mute.
- Apply: compute a grouping diff from the live topology, then execute leaves, per-room volume and mute, and joins, in that order. Full apply and `--only` use the same planner in `internal/cli`.

Reapplying a scene with matching groups issues no grouping commands.
