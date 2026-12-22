---
title: sonos play-url
description: Play YouTube, podcast, radio, and other URLs through a short-lived Sonos-safe proxy.
---

# `sonos play-url`

Starts a local daemon that turns a URL into a Sonos-safe MP3 stream, points the target room at it, and lets the daemon exit when playback ends or goes idle.

Use this for most web audio. It is more reliable than handing Sonos a temporary media URL directly because your machine resolves the page, downloads the source, and serves Sonos plain MP3 over the local network.

## Synopsis

```
sonos play-url <url> --name "<Room>" [flags]
```

## What It Accepts

- YouTube and other `yt-dlp` supported pages (single track).
- YouTube videos that only expose HLS audio formats; `yt-dlp` downloads the HLS media and pipes it into `ffmpeg`.
- YouTube / YouTube Music playlist pages (e.g. `https://music.youtube.com/playlist?list=…`) — auto-detected and every track is enqueued.
- Other `yt-dlp` playlist pages when forced with `--playlist`, provided `yt-dlp` reports usable item URLs.
- Direct podcast/audio URLs such as `.mp3`, `.m4a`, `.aac`, `.flac`, `.m3u8`.
- Radio streams and other URLs that `ffmpeg` can read.

`play-uri` sends an exact URI to Sonos. `play-url` is the smarter compatibility path.

## Requirements

- `ffmpeg` must be installed and available on `PATH`, or passed with `--ffmpeg`.
- `yt-dlp` must be installed for YouTube, YouTube Music playlists, SoundCloud-style pages, and other media pages, or passed with `--yt-dlp`.
- The Sonos speaker must be able to reach your machine on the proxy address printed by the command.

## Playlist Mode

A URL is treated as a playlist when it points to an unambiguous YouTube / YouTube Music playlist page (`?list=…` with no video id). In that case `play-url`:

1. Enumerates every item with `yt-dlp --flat-playlist`.
2. Starts a single local proxy that exposes `track-001.mp3`, `track-002.mp3`, … under unguessable paths, each backed by its own `yt-dlp -o - | ffmpeg → MP3` pipeline.
3. Clears the queue, calls `AddURIToQueue` once per track (with DIDL metadata derived from the title and reported duration), then plays from track 1.

The proxy prepares the first two extractions at startup. Each track GET starts preparation for that track and the next one, then waits for its own saved extraction. HEAD requests can return immediately. If preparation fails, the proxy tries downloading from the page URL and can prepare it again on a later request.

Use `--playlist` to force playlist mode on an ambiguous watch+playlist URL (`?v=…&list=…`) or another `yt-dlp` playlist page. Use `--no-playlist` to force single-track mode. `--playlist-limit N` caps the number of items enqueued.

## Flags

| Flag | What it does |
| --- | --- |
| `--resolver auto|direct|yt-dlp` | Pick URL resolution strategy. Default: `auto`. |
| `--yt-dlp string` | Path to `yt-dlp`. |
| `--ffmpeg string` | Path to `ffmpeg`. |
| `--media-format string` | `yt-dlp` format selector. Defaults to AAC/M4A first. |
| `--title string` | Override stream title. |
| `--provider string` | Override source/provider label. |
| `--bitrate string` | MP3 proxy bitrate. Default: `192k`. |
| `--port int` | Local proxy port. Default: random free port. |
| `--playlist` | Force playlist mode (enumerate every track and enqueue). |
| `--no-playlist` | Force single-track mode for playlist URLs. |
| `--playlist-limit int` | Maximum number of items to enqueue in playlist mode. `0` (default) means no limit. |

## Examples

```bash
sonos play-url --name "Office" "https://www.youtube.com/watch?v=-n_rdQIVahw"
sonos play-url --name "Office" "https://music.youtube.com/playlist?list=PL..."
sonos play-url --name "Office" --playlist-limit 10 "https://music.youtube.com/playlist?list=PL..."
sonos play-url --name "Office" --playlist "https://www.youtube.com/watch?v=-n_rdQIVahw&list=PL..."
sonos play-url --name "Office" --no-playlist "https://www.youtube.com/watch?v=-n_rdQIVahw&list=PL..."
sonos play-url --name "Office" "https://example.com/podcast/episode.mp3"
sonos play-url --name "Office" --resolver yt-dlp "https://soundcloud.com/example/track"
```

## Metadata

For single-stream playback, `sonoscli` sends the resolved title/provider as Sonos DIDL metadata, so status and the Sonos app can show the actual media title instead of a generic proxy name. If the speaker requests ICY metadata, the daemon also interleaves the resolved media title and provider while the MP3 stream is served. Finite playlist tracks are served as plain MP3 queue items with DIDL metadata so Sonos can advance cleanly from track to track.

## Lifecycle

The command launches the proxy in the background. On Unix, playback can continue after the terminal closes. The command stops the proxy if playlist queueing or playback setup fails, or if you press Ctrl+C before playback starts. The proxy exits when the source naturally ends or after it has been idle for a short grace period.

## Startup

For a single media page, `play-url` resolves it once and the proxy gives the saved extraction to `yt-dlp` for each connection. If a download produces no audio, the proxy retries that connection once by asking `yt-dlp` to fetch the page URL again.

If source audio takes longer than a second to arrive, the proxy sends one-second chunks of silent MP3 to keep Sonos connected. It switches to the source audio between chunks. A single-item proxy stays available for three idle seconds after delivery so the speaker can reconnect after a probe.

After starting a single item or the first playlist track, the command checks the speaker every 250 ms for up to 50 seconds. The proxy drops a source that delivers no audio within 45 seconds. It confirms startup when Sonos reports `PLAYING` and the proxy has sent source audio. Two consecutive `STOPPED` or `NO_MEDIA_PRESENT` states stop the proxy and report `speaker stopped before audio started (daemon log: <path>)` unless delivery is complete. Without source audio at the deadline the command fails and stops the proxy. If the speaker state cannot be read, the proxy alone decides. JSON output includes the last observed `state`, or an empty string if the check could not read one.
