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
internal/appconfig/        # Local defaults and config.json storage
```

`internal/cli` builds the whole command tree from one `app` value. It holds the global flags, the config and cache directories, and the functions that reach speakers. There is no package-level state, so tests build their own `app` against an in-memory household and run in parallel.

## Command flow

Commands that need a speaker follow the same targeting path:

1. **Parse flags** with Cobra and validate command arguments before making network calls.
2. **Get topology.** With `--ip`, query that speaker directly. Otherwise, discover topology and resolve `--name` against visible rooms by exact name, case-insensitive name, or unique case-insensitive substring.
3. **Choose the SOAP endpoint.** Playback, queue, favorites, and status use the room's group coordinator. Room volume and mute use the room's own address. Group volume and mute use the coordinator. With `--ip`, transport commands can still use the supplied address if topology is unavailable.
4. **Issue SOAP** to the appropriate UPnP service on the selected speaker.
5. **Format output** according to `--format plain|json|tsv`.

## Topology is the source of truth

`ZoneGroupTopology.GetZoneGroupState` returns groups, coordinators, rooms, and bonded satellites. Discovery queries SSDP responders concurrently and prefers the member set agreed on by multiple speakers. A named command can use an exact or case-insensitive match from a visible responder as soon as it arrives.

Each visible responder supplies the coordinator for its own room within the selected member set. Rooms that cannot be reached directly use the grouping available from discovery.

Commands that need topology fetch it for each invocation. Shell completion separately caches room names for 30 seconds and can use stale names if its discovery request fails. Invisible and bonded devices are omitted from discovery and group status by default. Use `--all` to include them.

See [Discovery](discovery.md) for the SSDP details.

## SOAP client

`internal/sonos` ships a minimal SOAP client that:

- Formats request envelopes for `urn:schemas-upnp-org:service:*` actions, with arguments in the order the speaker declares them. SMAPI requests use the same writer.
- Sends them with the right `SOAPAction` header.
- Uses HTTP tracing to decide whether a timed-out mutation can be replayed via curl. Reads can use the fallback after sending.
- Parses response envelopes into Go structs per action.
- Surfaces UPnP fault codes as Go errors.

Only the actions the CLI needs are wired up:

| Service | Used for |
| --- | --- |
| `ZoneGroupTopology` | Rooms, groups, and coordinators |
| `AVTransport` | Playback, queue changes, and grouping |
| `RenderingControl` | Volume and mute of one room |
| `GroupRenderingControl` | Volume and mute of a whole group |
| `ContentDirectory` | Queue and favorites listings |
| `MusicServices`, `DeviceProperties`, `SystemProperties` | Service list and identifiers for SMAPI requests |

Protocol details that Sonos does not document mostly come from [SoCo](https://github.com/SoCo/SoCo).

## Eventing

`sonos watch` uses UPnP eventing (GENA): it starts a small HTTP server, sends `SUBSCRIBE` requests for `AVTransport` and `RenderingControl`, and re-renders state changes as they stream in. The callback URL must be reachable from the speaker, which is why your firewall may prompt on first run.

## Stream proxy

`sonos play-url` starts a detached local daemon for web audio. `sonos play youtube` uses the same single-item path. The foreground command resolves the target speaker, chooses a LAN-reachable local IP, and writes a private config file unique to that launch. It removes the file after the tokenized health check confirms readiness or startup fails. Once ready, it points Sonos at the generated `http://<local-ip>:<port>/...mp3` URL.

The daemon keeps Sonos on a simple MP3 stream while your machine handles the messy side:

- direct media URLs go through `ffmpeg`;
- for `yt-dlp` tracks, the daemon saves each extraction in a private temporary file and reuses it across downloads. A failed preparation or an empty download falls back to the page URL. The daemon removes the files on exit;
- HLS-only YouTube formats are downloaded by `yt-dlp` and piped into `ffmpeg`;
- YouTube / YouTube Music playlists expose one local MP3 path per track, then queue those paths with Sonos metadata. The proxy prepares the first two tracks at startup and looks ahead one track on each GET. Requests for the same track share preparation, which continues if a probe disconnects.

The proxy exits after EOF or an idle timeout. Requests from the speaker, including `HEAD` probes while a playlist is queued, reset that timeout. On Unix, it runs in a separate session to survive terminal closure. The foreground command stops it if setting up playback or queueing tracks fails, or if you interrupt the command before playback starts.

The proxy sends headers immediately and uses paced one-second chunks of silent MP3 if source audio takes longer than a second. Its token-protected health endpoint distinguishes waiting for real audio, sending real audio, and completed delivery. The foreground command checks both AVTransport and proxy health at startup. A source that delivers no audio within 45 seconds is dropped. Playback that is not confirmed within 50 seconds is an error. A completed single-item proxy stays available for three idle seconds so the speaker can reconnect after a probe.

## Output

The CLI supports three output formats.

- `plain` — the default; tuned for terminals.
- `json` — stable shape; suitable for `jq` and dashboards.
- `tsv` — easy `cut`/`awk`-able row format.

Errors go to stderr with a non-zero exit code. Commands stopped by Ctrl+C or SIGTERM exit with 130 and print no error, except `watch`, which exits with 0. A second Ctrl+C ends the process at once. `--debug` adds a structured trace to stderr. SOAP entries record the action, endpoint, response status, byte count, elapsed time, and request errors. Spotify and SMAPI enqueue diagnostics can also include item URIs and DIDL metadata.

## Configuration

Local defaults live in `sonoscli/config.json` under the platform's user config directory. Use `sonos config path` to see the full path and `sonos config set` or `sonos config unset` to change values. See [Config file locations](commands/sonos-config.md#where-it-lives).

## Scenes

Scenes are stored as JSON next to the config:

- Capture: walk the topology, snapshot each visible zone's coordinator, members, volume, and mute.
- Apply: compute a grouping diff from the live topology, then execute leaves, per-room volume and mute, and joins, in that order. Full apply and `--only` use the same planner in `internal/cli`.

Reapplying a scene with matching groups issues no grouping commands.
