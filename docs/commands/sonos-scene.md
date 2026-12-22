---
title: sonos scene
description: Save, list, apply, and delete scenes — named snapshots of grouping plus per-room volume / mute.
---

# `sonos scene`

A scene captures the current grouping (coordinators + members) and per-room volume / mute, and can be re-applied later.

```
sonos scene save   <name>
sonos scene list
sonos scene apply  <name> [--only "<Room>"]
sonos scene delete <name>
```

## `sonos scene save`

```bash
sonos scene save evening
sonos scene save weekday-morning
```

Walks the live topology and writes a JSON snapshot under your config directory.

## `sonos scene list`

```bash
sonos scene list
sonos scene list --format json
```

## `sonos scene apply`

```bash
sonos scene apply evening
sonos scene apply evening --only "Kitchen"
```

| Flag | What it does |
| --- | --- |
| `--only string` | Apply grouping, volume, and mute to a single saved room. Blank values are rejected. Omit this flag to apply the whole scene. |

Apply leaves groups as needed, restores volume and mute, then joins the saved groups. Absent and invisible speakers are skipped. If a speaker command fails, apply reports the error and keeps completed changes.

With `--only`, a room saved as standalone leaves any group with another visible room. A saved coordinator leaves only if it currently follows another room. A saved member joins the live group containing its saved coordinator, leaving first if it leads a different group with other visible rooms. Grouping stays the same if the member is already in that group or its saved coordinator is absent or invisible. The flag sends commands only to the named room and returns an error if that room is absent from the scene.

## `sonos scene delete`

```bash
sonos scene delete evening
```

## See also

- [Scenes](../scenes.md) — what's captured, what isn't, and how apply works under the hood.

Save preserves the existing file when a volume or mute read fails. Save and apply accept `--ip <speaker-ip>` to bypass discovery for the topology query.
