---
title: sonos watch
description: Subscribe to live AVTransport and RenderingControl events from a speaker and stream changes.
---

# `sonos watch`

Subscribes to UPnP eventing on the target speaker and prints state changes as they arrive. Stop with Ctrl+C, SIGTERM, or `--duration`.

## Synopsis

```
sonos watch --name "<Room>" [--duration 30s] [--format plain|json|tsv]
```

## Flags

| Flag | Default | What it does |
| --- | --- | --- |
| `--duration duration` | `0` | Stop after this duration. `0` waits for Ctrl+C or SIGTERM. |

Plus all [global flags](README.md).

## Examples

```bash
sonos watch --name "Kitchen"
sonos watch --name "Kitchen" --duration 30s
sonos watch --name "Kitchen" --format json | jq --unbuffered -r '.nowPlaying.title // empty'
sonos watch --name "Kitchen" --format tsv
```

## Output

- Plain output summarizes DIDL metadata as `Title / Artist / Album`, omitting missing fields.
- JSON emits one object per event with `time`, `service`, `sid`, `seq`, and `vars`. When the event includes parseable current-track metadata, `nowPlaying` has the same shape as in `sonos status --format json`.
- TSV emits one row per variable with `time`, `service`, `sid`, variable name, and raw value. Tabs and line breaks in values become spaces.

Malformed event XML includes a `parse_error` variable alongside any variables already decoded.

## How it works

1. Starts a local HTTP callback server that accepts `NOTIFY` bodies up to 1 MiB. Initial notifications are queued until their subscription IDs can be matched to a service.
2. Requests 30-minute subscriptions to `AVTransport/Event` and `RenderingControl/Event`. Each finite lease is renewed halfway through the time the speaker actually granted.
3. If renewal fails, requests a fresh subscription and retries with increasing delays up to 30 seconds. Each service reports the interruption and recovery once on stderr.
4. On exit, sends both `UNSUBSCRIBE` requests concurrently with a two-second timeout.

## Firewall

The speaker has to be able to reach **your machine** on the chosen callback port. On macOS / Windows you'll likely see a firewall prompt the first time. Allow it, or limit the rule to your Sonos VLAN.

If your network blocks inbound from the Sonos subnet, eventing won't work — fall back to polling [`sonos status`](sonos-status.md).
