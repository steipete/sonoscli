---
title: Discovery
description: How sonoscli finds your speakers — SSDP, ZoneGroupTopology, and the subnet-scan fallback.
---

# Discovery

Finding speakers reliably on real-world networks is the trickiest part of any Sonos client. `sonoscli` uses three layers, in order, and falls back gracefully.

## 1. SSDP M-SEARCH (fast path)

```
Multicast: 239.255.255.250:1900
Query:     M-SEARCH * HTTP/1.1
ST:        urn:schemas-upnp-org:device:ZonePlayer:1
```

Each responding speaker returns a `LOCATION` header that points at:

```
http://<speaker-ip>:1400/xml/device_description.xml
```

The search sends three requests, spaced about 300 ms apart with the default timeout. Topology queries start as replies arrive. The retries cover UDP packet loss and transient send errors.

## 2. ZoneGroupTopology

Each distinct SSDP responder is queried concurrently:

```
SOAP: ZoneGroupTopology.GetZoneGroupState
On:   http://<ip>:1400/ZoneGroupTopology/Control
```

The response lists groups, coordinators, room members, and bonded satellites. When a responder lists itself as a visible member and its topology has an exact or case-insensitive match for the requested room name, a named command can use that response immediately. Unique substrings are resolved after discovery has selected a topology. SMAPI commands without a target can use the first visible responder.

Named commands check the requested rooms' own grouping in parallel if they did not provide the selected reply, with up to two seconds for the follow-up. `group join --ip` also checks the destination room directly.

Otherwise, discovery collects responses for up to 1.5 seconds (half the discovery timeout when it is 2 seconds or less). Once the SSDP window ends, outstanding topology queries have up to another 250 ms when at least one reply is available. If none has arrived, outstanding queries can use the rest of the timeout. When responders list themselves as visible, only those responders vote. Discovery picks the member set with the most votes, then the larger member set. The lowest responder IP breaks remaining ties. An unbonded invisible subwoofer can still report rooms that have left the system.

`discover` and `group status` show visible rooms by default. Pass `--all` to include invisible and bonded devices.

## 3. Subnet scan

When SSDP yields no usable topology, including when all sends fail, `sonoscli` probes eligible local IPv4 subnets for TCP port `1400`. The scan respects each interface mask, caps each subnet at a /24, and skips point-to-point interfaces and /31 or /32 networks. Link-local addresses are eligible only when there is no other candidate. The first speaker to return a valid `device_description.xml` stops the scan and is queried for topology.

If topology is still unavailable, `sonos discover` falls back to SSDP responders' device descriptions. This can produce a partial room list.

## Name completion

Each command that needs topology fetches it anew. Shell completion for `--name` caches room names locally for 30 seconds and can use older cached names if discovery fails.

## Tips for flaky networks

- Use `sonos status --ip 10.0.0.42` to query a known speaker directly and skip discovery.
- Default discovery waits up to 15 seconds. Use a higher `--timeout` on especially slow Wi-Fi, or `sonos config set defaultTimeout 20s` to make it sticky.
- Make sure your machine and your Sonos are on the same VLAN. Sonos does not route across L3 boundaries by default.
- If macOS reports that it has no route to a speaker, check System Settings > Privacy & Security > Local Network.
- For UPnP eventing (`sonos watch`), your machine must be reachable from the speaker on the chosen callback port.
