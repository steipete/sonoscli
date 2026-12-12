---
title: sonos play youtube
description: Play one YouTube video on Sonos through a local MP3 proxy.
---

# `sonos play youtube`

A shortcut for playing one YouTube video with the same local MP3 proxy and startup checks as [`sonos play-url`](sonos-play-url.md).

## Synopsis

```
sonos play youtube <url> --name "<Room>" [--yt-dlp <path>] [--ffmpeg <path>] [--media-format <selector>] [--title "<title>"]
```

## Requirements

- `yt-dlp` must be installed and available on `PATH`, or passed with `--yt-dlp`.
- `ffmpeg` must be installed and available on `PATH`, or passed with `--ffmpeg`.
- The Sonos speaker must be able to reach the machine running the proxy.

## Flags

| Flag | What it does |
| --- | --- |
| `--yt-dlp string` | Path to `yt-dlp` (default: `yt-dlp`). |
| `--ffmpeg string` | Path to `ffmpeg` (default: `ffmpeg`). |
| `--media-format string` | AAC/M4A-first `yt-dlp` format selector. |
| `--title string` | Override the display title (defaults to the YouTube title). |
| `--radio` | Deprecated. The proxy already plays as a radio stream. |

## Examples

```bash
sonos play youtube --name "Kitchen" "https://www.youtube.com/watch?v=-n_rdQIVahw"
```

For a URL that includes a playlist or YouTube radio queue, `sonoscli` plays only the selected/current video:

```bash
sonos play youtube --name "Kitchen" "https://www.youtube.com/watch?v=-n_rdQIVahw&list=RD-n_rdQIVahw&start_radio=1"
```

To enqueue a YouTube / YouTube Music playlist, use `play-url` instead:

```bash
sonos play-url --name "Kitchen" "https://music.youtube.com/playlist?list=PL..."
sonos play-url --name "Kitchen" --playlist "https://www.youtube.com/watch?v=-n_rdQIVahw&list=PL..."
```

## How it works

The proxy reuses the initial extraction to download with `yt-dlp` and transcodes the audio with `ffmpeg`. Sonos plays the proxy URL, which is also reported as `uri` and `publicUrl` in JSON. See [Startup](sonos-play-url.md#startup) for the transport state check and error behavior.
