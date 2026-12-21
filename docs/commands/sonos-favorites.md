---
title: sonos favorites
description: List Sonos Favorites and play one by index or title.
---

# `sonos favorites`

Lists and plays Sonos Favorites — the `FV:2` container in `ContentDirectory`.

```
sonos favorites list --name "<Room>" [--start N] [--limit N]
sonos favorites open --name "<Room>" [<title>] [--index <n>] [--item <n>]
```

## `sonos favorites list`

```bash
sonos favorites list
sonos favorites list --name "Kitchen" --limit 10
sonos favorites list --name "Kitchen" --format json | jq -r '.items[].item.title'
```

| Flag | Default | What it does |
| --- | --- | --- |
| `--start int` | `0` | Starting index (0-based). |
| `--limit int` | `50` | Max results. |

## `sonos favorites open`

Plays a favorite by exact title (case-insensitive) or by 1-based index from `sonos favorites list`.

```bash
sonos favorites open --name "Kitchen" "Morning Coffee"
sonos favorites open --name "Kitchen" --index 3
sonos favorites open --name "Kitchen" "Trending Now" --item 2
```

A saved radio folder plays its first station by default. Use `--item N` to choose a different station, counting from 1. JSON output includes the selected station and the folder's ID, service name, and total entries.

Tip: for services where direct CLI search/playback is not available, such as YouTube Music, save the album or playlist as a Sonos Favorite in the Sonos app, then open that favorite from `sonoscli`.

## How it works

- `list` calls `ContentDirectory.Browse(ObjectID=FV:2)` and parses the DIDL-Lite favorites.
- `open` resolves the favorite. Stream and track favorites play directly. For saved radio folders, it browses the service and plays the selected station directly.
- Container favorites such as service-side albums and playlists use the Sonos queue path: clear the queue, enqueue the container with `AddURIToQueue`, switch playback to the queue, seek to the first enqueued track, then `Play`.
