---
title: sonos smapi
description: Browse and search Sonos music services via the SMAPI protocol.
---

# `sonos smapi`

SMAPI (Sonos Music API) is the protocol the Sonos app uses to browse and search music services. Sonos Radio can be searched without account linking. It publishes no top-level list, so `browse` needs a folder ID there, for example the one in the JSON output of `sonos favorites open`. Some services, such as Spotify, require local SMAPI authentication.

```
sonos smapi services
sonos smapi categories --service "<Service>"
sonos smapi search     --service "<Service>" --category <cat> <query>
sonos smapi browse     --service "<Service>" [--id <container>] [--recursive]
```

All four commands support headerless `--format tsv` output. `services` prints name, auth, ID, service type, and secure URI. `categories` prints one category per line. `search` and `browse` print a 1-based index, item type, title, and ID.

## `sonos smapi services`

Lists the Sonos music-service catalog available to the household/region. A listed service is not necessarily authenticated for local SMAPI search yet.

```bash
sonos smapi services
sonos smapi services --format json
```

## `sonos smapi categories`

Lists the searchable categories for one service.

```bash
sonos smapi categories --service "Spotify"
```

| Flag | Default | What it does |
| --- | --- | --- |
| `--service string` | `Spotify` | Music service name (as shown in `sonos smapi services`). |

## `sonos smapi search`

Searches a music service. Run `sonos smapi categories --service "<Service>"` to see its search categories. TuneIn publishes `stations` and `podcasts`.

```bash
sonos smapi search --service "Spotify" --category tracks "miles davis"
sonos smapi search --service "Spotify" --category albums --limit 25 "kind of blue"
sonos smapi search --service "TuneIn" --category stations "BBC Radio"

# Pick a result and play it
sonos smapi search --service "Spotify" --category tracks "miles davis" \
  --open --name "Kitchen" --index 1
```

| Flag | Default | What it does |
| --- | --- | --- |
| `--service string` | `Spotify` | Service name. |
| `--category string` | `tracks` | Category — service-dependent (`tracks`, `albums`, `artists`, `playlists`). |
| `--limit int` | `10` | Max results (1–200, service-dependent). |
| `--index int` | `1` | Result index for `--open` / `--enqueue` (1-based). |
| `--open` | off | Play the selected result. Requires `--name` / `--ip`. |
| `--enqueue` | off | Enqueue the selected result. Requires `--name` / `--ip`. |

## `sonos smapi browse`

Browse a music service container hierarchically.

```bash
sonos smapi browse --service "Spotify" --id root
sonos smapi browse --service "Spotify" --id <some-container-id>
sonos smapi browse --service "Spotify" --id root --recursive
```

| Flag | Default | What it does |
| --- | --- | --- |
| `--service string` | `Spotify` | Service name. |
| `--id string` | `root` | Container/item id. Use `root` to start. |
| `--limit int` | `50` | Max results. |
| `--recursive` | off | Recursively browse (service-dependent). |
| `--index int` | `1` | Result index for `--open` / `--enqueue`. |
| `--open` | off | Play selected item. |
| `--enqueue` | off | Enqueue selected item. |

## Playback compatibility

Use `--open` to play radio stations directly. Radio playback leaves the queue untouched. Spotify results use dedicated Spotify queue URIs. Other queueable results use the generic Sonos queue path with SoCo-compatible metadata.

## Authenticating a service

Some services need a one-time DeviceLink/AppLink flow before SMAPI search works. See [`sonos auth smapi`](sonos-auth-smapi.md).

## See also

- [Spotify & SMAPI](../spotify-and-smapi.md) — picking the right path.
