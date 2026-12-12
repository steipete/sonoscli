---
title: sonos discover
description: Find every Sonos speaker on the local network and print room name, IP, and UDN.
---

# `sonos discover`

Queries SSDP responders for the full zone topology and uses the member set the speakers agree on. If SSDP yields no usable topology, it tries a local subnet scan. If topology is still unavailable, it can list SSDP device descriptions.

## Synopsis

```
sonos discover [--all] [--format plain|json|tsv] [--timeout 15s]
```

## Flags

| Flag | Default | What it does |
| --- | --- | --- |
| `--all` | off | Include invisible/bonded devices (stereo-pair secondaries, surrounds). |

Plus all [global flags](README.md).

## Examples

```bash
sonos discover
sonos discover --format json
sonos discover --all
sonos discover --format json | jq -r '.[].name'
```

## How it works

1. Send SSDP M-SEARCH for `urn:schemas-upnp-org:device:ZonePlayer:1` on `239.255.255.250:1900`, with retries.
2. Query `ZoneGroupTopology.GetZoneGroupState` on each distinct responder as it answers. Prefer topology from visible responders, then the member set with the most agreement.
3. If SSDP yields no topology, scan eligible local IPv4 subnets for TCP `1400` and query the first speaker found.
4. If topology is available, filter invisible and bonded devices unless `--all` is set. Otherwise, try the device descriptions from SSDP.

When no speakers respond and there is no transport error, JSON output is `[]`.

See [Discovery](../discovery.md) for details.
