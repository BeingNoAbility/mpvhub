# Chapter Auto-Skip (`mpvhub/chapter-skip`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Automatically skip anime openings, endings, credits, and sponsor chapters with one-key undo.

## Features

- **Auto Skip & Notify Only modes**: Skip matching chapters automatically (`auto`, default) once per chapter, or switch to `notify` mode to show an on-screen prompt so you can decide whether to skip with `Alt+Shift+k`.
- **One-key undo**: Changed your mind and want to watch an opening or ending? Press `Alt+u` to jump straight back to where the skipped chapter started.
- **Last-chapter next-file skip**: When a matching ending or credits chapter extends to the end of the file (or when you manually skip the final chapter), playback advances cleanly to the next playlist entry.
- **Safety duration cap**: Never auto-skips chapters longer than `max_duration_sec` (default `240` seconds), protecting full episodes or mislabeled acts from accidental skips.
- **Customizable Lua patterns & zero plugin conflicts**: Ships ready for common `opening`, `OP`, `ED`, `ending`, `credits`, `sponsor`, `preview`, and `recap` titles, accepts custom case-insensitive Lua patterns, and uses a dedicated virtual slot (`slot:mpvhub.chapter-skip`) so it works alongside online SponsorBlock plugins without conflict.
- **100% local & privacy-safe**: Inspects only embedded chapter titles inside your video file with zero internet requests; optional `sync_api_token` is protected with `0600` file permissions and write-only secret handling.

## Requirements

- Stock **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`** (recommended for one-click installation, visual Studio settings, managed shortcuts, and live OSD language sync; also works standalone in vanilla `mpv`)

## Installation

- **Plugin Store (Recommended)**: Open **`mpvhub` Studio**, search for **Chapter Auto-Skip**, and click **Install**. Also bundled in the **mpvhub Official Essentials** and **Anime 4K + Danmaku** Starter Packs.
- **CLI**:
  ```bash
  mpvhub install mpvhub/chapter-skip
  ```

For standalone `mpv` without `mpvhub`, see **Manual Installation** in the Technical Details section below.

## Shortcuts & Usage

| Default Key | Action |
| --- | --- |
| `Alt+k` | Toggle chapter auto-skip on or off |
| `Alt+Shift+k` | Skip the current chapter immediately (advances to the next playlist item on the final chapter) |
| `Alt+u` | Undo the last chapter skip and return to where it started |

> All shortcuts can be customized visually inside **`mpvhub` Studio** without editing `input.conf`.

## Configuration

Edit all settings visually inside **`mpvhub` Studio** (changes take effect live while watching) or directly in `~~/script-opts/chapter_skip.conf`:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `enabled` | `yes` \| `no` | `yes` | Enable chapter auto-skip by default. |
| `skip_mode` | `auto` \| `notify` | `auto` | `auto` skips matching chapters automatically; `notify` only shows an OSD prompt. |
| `max_duration_sec` | `30`–`600` s (step `10`) | `240` | Chapters longer than this limit are never auto-skipped. |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `mpvhub` Studio live via `user-data/mpvhub-locale`, or force Simplified Chinese `zh-CN` / English `en`). |
| `osd_color` | hex color | `#FFB74D` | Hex accent color for on-screen status notices. |
| `custom_patterns` | string | `opening,^op$,^op%s,^ed$,^ed%s,ending,credits,sponsor,preview,recap` | Comma-separated (or semicolon-separated) case-insensitive Lua patterns matched against chapter titles. |
| `sync_api_token` | write-only secret | *(empty)* | Optional rule-sync API token stored with `0600` permissions; write-only protected even offline or after `--local` install. |

<details>
<summary><strong>Technical Details & Manual Installation</strong></summary>

### Architecture & Runtime Notes

- Pure Lua L2 script (`scripts/chapter_skip.lua`) for stock `mpv >= 0.37` with full manifest `optionsSchema` (`bool`, `select`, `range`, `color`, `string`, `secret`), live `script-opts` hot-reload via `mp.options.read_options`, and live `user-data/mpvhub-locale` sync.
- Declares `provides: ["slot:mpvhub.chapter-skip"]` so it never collides with `slot:sponsor-skip` or online SponsorBlock plugins.
- Tracks skipped and notified chapter indices per file (resetting cleanly on `start-file`), matches patterns safely via `pcall`, escapes ASS control characters in chapter titles for OSD output, and triggers `playlist-next weak` when an ending chapter reaches within `0.5s` of file duration.
- `sync_api_token` uses manifest `type: secret`, enforced via `LockedPackage.OptionsSchema` even offline or after `--local` install, written with `0600` permissions, write-only 3-state semantics, and CAS 409 `secretsRedacted` protection.
- Publishes runtime state properties: `user-data/mpvhub-chapter-skip-enabled`, `user-data/mpvhub-chapter-skip-mode`, and `user-data/mpvhub-chapter-skip-last`.

### Managed Keybindings & Script Messages

| Default Key | Command |
| --- | --- |
| `Alt+k` | `script-message mpvhub-chapter-skip-toggle` |
| `Alt+Shift+k` | `script-message mpvhub-chapter-skip-now` |
| `Alt+u` | `script-message mpvhub-chapter-skip-undo` |

### Manual Installation (Standalone `mpv >= 0.37`)

1. Copy [`scripts/chapter_skip.lua`](scripts/chapter_skip.lua) to `~~/scripts/chapter_skip.lua` (`~/.config/mpv/scripts/` on Linux/macOS or `%APPDATA%\mpv\scripts\` on Windows).
2. Optionally copy [`script-opts/chapter_skip.conf`](script-opts/chapter_skip.conf) to `~~/script-opts/chapter_skip.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+k script-message mpvhub-chapter-skip-toggle
Alt+Shift+k script-message mpvhub-chapter-skip-now
Alt+u script-message mpvhub-chapter-skip-undo
```

</details>

## License

MIT License — see [LICENSE](LICENSE). Clean-room implementation inspired by `dyphire/chapterskip`.
