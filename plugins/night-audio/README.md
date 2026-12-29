# Night Audio & Clear Voice (`mpvhub/night-audio`)

English | [简体中文](README.zh-CN.md)

[mpvhub](../../README.md) · [All Official Plugins](../README.md)

Tame sudden loud explosions for late-night viewing or boost dialogue clarity without touching your other audio filters.

## Features

- **Night Mode (loudness taming)**: Softens sudden loud explosions and wide dynamic spikes with three selectable compression strengths (`Gentle`, `Balanced`, and `Strong`) so late-night viewing stays comfortable without constantly reaching for the volume knob.
- **Clear Voice (dialogue boost)**: Cuts low-frequency rumble (`85 Hz` high-pass), lifts the core vocal presence band (`2.2 kHz`, tunable from `+1 dB` to `+9 dB`), and applies gentle loudness leveling so spoken lines stay crisp and easy to follow.
- **Preserves your existing audio filters**: Uses exclusively its own labeled audio filter (`@mpvhub_night_audio`) via `af add` and `af remove`, never overwriting or interfering with your existing `af` filter chain; cleans up cleanly on shutdown.
- **Remembers your mode across episodes**: Optionally keeps your manually chosen audio mode when moving to the next episode or movie (`remember_across_files=yes`), or starts silently in your preferred `default_mode`.
- **Zero dependencies & live hot-reload**: Pure Lua script using `mpv`'s built-in FFmpeg `lavfi` filters with zero subprocesses and zero network access; adjusting `night_strength` or `voice_boost_db` updates the active audio filter live while watching.

## Requirements

- Stock **`mpv >= 0.37.0`**
- **`mpvhub >= 0.2.0`** (recommended for one-click installation, visual Studio settings, managed shortcuts, and live OSD language sync; also works standalone in vanilla `mpv`)

## Installation

- **Plugin Store (Recommended)**: Open **`mpvhub` Studio**, search for **Night Audio & Clear Voice**, and click **Install**. Also bundled in the **mpvhub Official Essentials**, **Cinema HDR**, **Late-Night Cozy Bedside**, and **Low-Power Laptop** Starter Packs.
- **CLI**:
  ```bash
  mpvhub install mpvhub/night-audio
  ```

For standalone `mpv` without `mpvhub`, see **Manual Installation** in the Technical Details section below.

## Shortcuts & Usage

| Default Key | Action |
| --- | --- |
| `Alt+a` | Cycle sound modes: **Off (Original) -> Night Mode -> Clear Voice** |
| `Alt+Shift+a` | Disable Night Audio / Clear Voice immediately and return to original sound |

> All shortcuts can be customized visually inside **`mpvhub` Studio** without editing `input.conf`.

## Configuration

Edit all settings visually inside **`mpvhub` Studio** (changes take effect live while watching) or directly in `~~/script-opts/night_audio.conf`:

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `default_mode` | `off` \| `night` \| `voice` | `off` | Sound profile enabled automatically when `mpv` starts (`Off (Original)`, `Night Mode (Tame Loud Peaks)`, or `Clear Voice (Dialogue Boost)`). |
| `night_strength` | `gentle` \| `medium` \| `strong` | `medium` | How strongly sudden loud peaks are softened in Night Mode (`Gentle`, `Balanced`, or `Strong`). |
| `voice_boost_db` | `1`–`9` dB (step `1`) | `4` | Mid-range (`2.2 kHz`) vocal presence lift applied in Clear Voice mode. |
| `remember_across_files` | `yes` \| `no` | `yes` | Keep your chosen sound mode when switching to the next video (`no` resets to `default_mode` on `start-file`). |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | On-screen message language (`auto` follows `mpvhub` Studio live via `user-data/mpvhub-locale`, or force Simplified Chinese `zh-CN` / English `en`). |
| `osd_color` | hex color | `#81C784` | Hex accent color for on-screen status notices. |

<details>
<summary><strong>Technical Details & Manual Installation</strong></summary>

### Managed Keybindings & Script Messages

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+a` | `script-message mpvhub-night-audio-cycle` | Cycles `off` -> `night` -> `voice` |
| `Alt+Shift+a` | `script-message mpvhub-night-audio-off` | Switches directly to `off` |
| *(unbound)* | `script-message mpvhub-night-audio-set <off\|night\|voice>` | Sets a specific mode directly |

### Architecture & Audio Filter Graphs

- Pure Lua L2 script (`scripts/night_audio.lua`) with zero subprocesses, zero network access, and zero external dependencies; declares virtual slot `slot:mpvhub.night-audio`.
- Attaches and removes only `@mpvhub_night_audio` via `af add` / `af remove`, strictly preserving any existing user or third-party `af` chain, and removes the filter on `shutdown`.
- Hot-reloads options via `mp.options.read_options` (changing `night_strength` in `night` mode or `voice_boost_db` in `voice` mode updates the active filter immediately).
- **FFmpeg `lavfi` filter graphs**:
  - `night` (`gentle`): `lavfi=[acompressor=threshold=-16dB:ratio=3:attack=20:release=250:makeup=2,dynaudnorm=f=150:g=15:p=0.9:m=6]`
  - `night` (`medium`): `lavfi=[acompressor=threshold=-20dB:ratio=4:attack=15:release=250:makeup=3,dynaudnorm=f=150:g=15:p=0.9:m=10]`
  - `night` (`strong`): `lavfi=[acompressor=threshold=-24dB:ratio=6:attack=10:release=300:makeup=4,dynaudnorm=f=100:g=11:p=0.9:m=14]`
  - `voice`: `lavfi=[highpass=f=85,equalizer=f=2200:t=q:w=1.0:g=<voice_boost_db>,dynaudnorm=f=200:g=15:p=0.9:m=6]`
- Publishes runtime state properties: `user-data/mpvhub-night-audio-mode` and `user-data/mpvhub-night-audio-filter`.

### Manual Installation (Standalone `mpv >= 0.37`)

1. Copy [`scripts/night_audio.lua`](scripts/night_audio.lua) to `~~/scripts/night_audio.lua`.
2. Copy [`script-opts/night_audio.conf`](script-opts/night_audio.conf) to `~~/script-opts/night_audio.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+a script-message mpvhub-night-audio-cycle
Alt+Shift+a script-message mpvhub-night-audio-off
# Optional direct mode binding (off | night | voice):
# Ctrl+Alt+a script-message mpvhub-night-audio-set night
```

</details>

## License

MIT License — see [LICENSE](LICENSE).
