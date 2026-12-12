---
title: sonos status
description: Print current playback state of a room — transport, track, time, volume, mute.
---

# `sonos status`

Prints coordinator status: transport state, track URI, position, volume, mute. Parses `TrackMetaData` when available to show title / artist / album / album art. Aliased as `sonos now`.

## Synopsis

```
sonos status --name "<Room>" [--format plain|json|tsv]
sonos now    --name "<Room>"
```

## Examples

```bash
sonos status --name "Kitchen"
sonos now    --name "Kitchen"
sonos status --name "Kitchen" --format json | jq -r '.nowPlaying.title'
sonos status --ip 10.0.0.42
```

## What you get

In `plain`:

- transport state (PLAYING / PAUSED_PLAYBACK / STOPPED / TRANSITIONING)
- current track title / artist / album (when present)
- track position / duration
- volume + mute

In `json`, the same fields with stable keys.

## How it works

- Resolves the target's group coordinator (status reflects the group, not a satellite).
- Reads the device description, transport info, position info, volume, and mute from the coordinator in parallel. If any reads fail, the command reports the first error in that order.
- Decodes the `TrackMetaData` DIDL-Lite XML for human-readable track info.

For continuous updates, prefer [`sonos watch`](sonos-watch.md) over polling.
