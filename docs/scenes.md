---
title: Scenes
description: Capture grouping plus per-room volume and mute as a named scene, then re-apply later.
---

# Scenes

A **scene** is a named snapshot of your Sonos system: which speakers are grouped, who is the coordinator of each group, and what volume / mute each room is at. Save one when the house feels right, restore it on demand.

## Save what you have right now

```bash
sonos scene save evening
```

This walks the live topology, snapshots every visible zone (and its members, volume, and mute), and stores the scene under your config directory.

## List, apply, delete

```bash
sonos scene list
sonos scene apply evening
sonos scene delete evening
```

Apply is idempotent. It stops at the first failed speaker command and keeps completed changes.

## Targeting one room

```bash
sonos scene apply evening --only "Kitchen"
```

`--only` sends grouping and audio commands only to the named visible room. A room absent from the scene is an error.

- A room saved as standalone leaves if its current group contains another visible room.
- A saved coordinator of a multi-room group keeps the group it currently leads. If it currently follows another room, it leaves to become a coordinator.
- A saved member joins the group its saved coordinator currently belongs to. If the rooms are already together or the saved coordinator is absent or invisible, grouping stays as it is. If the selected room leads a different group with other visible rooms, it leaves before joining.

Apply restores the selected room's saved volume and mute, even when its grouping requires no change.

## What's captured (and what isn't)

Captured:

- Grouping (coordinator + members) per zone
- Per-room volume (0–100)
- Per-room mute state

**Not** captured:

- Currently playing track or queue contents
- EQ / loudness / surround levels
- Bonded satellite topology (preserved but not edited)

If you want a scene that also re-loads a queue, save the queue separately (e.g. capture a Spotify URI) and chain commands in a shell script:

```bash
sonos scene apply evening
sonos open --name "Living Room" spotify:playlist:37i9dQZF1DXcBWIGoYBM5M
```

## How apply works

1. Read current topology.
2. Compare visible rooms against the saved grouping. Groups that already match need no grouping commands.
3. Execute the required leaves. A saved coordinator leaves if it currently follows another room. A room that leads other visible rooms and needs to join elsewhere leaves first, so the remaining rooms keep their group.
4. Restore saved per-room volume and mute, so no room joins a playing group at its old level. A room that ends up muted is muted first; any other room gets its volume first.
5. Join rooms to their saved coordinators as needed.

Full apply gives a room its own group when its saved coordinator is absent or invisible. Extra visible rooms leave a group when its coordinator remains in charge of a saved group. Absent or invisible rooms receive no commands.

## File layout

Scenes live alongside `config.json` in the [sonoscli config directory](commands/sonos-config.md#where-it-lives).

```
<user-config-dir>/sonoscli/scenes.json
```

The format is intentionally readable and stable; you can hand-edit a scene file if you really want to.

Saving a scene fails without replacing the saved file if any volume or mute read fails. Use `--ip <speaker-ip>` with save or apply to read topology directly from that speaker, bypassing discovery.
