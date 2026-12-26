# Night Audio & Clear Voice / 深夜护耳与人声增强 (`mpvhub/night-audio`)

[mpvhub](../../README.md) · [All Official Plugins / 全部官方插件](../README.md)

## What It Does / 它能做什么

Action movies love pairing whisper-quiet dialogue with sudden, room-shaking explosions — awkward late at night or in shared rooms. Press one key to switch between **Night Mode** (softens sudden loud peaks) and **Clear Voice** (lifts spoken dialogue so every line is easy to hear), while **leaving all of your existing audio settings completely untouched**.

深夜看片最怕对白小得听不清、突然一声爆炸震耳朵。按一下快捷键即可在 **深夜护耳**（柔和压低突发巨响）与 **清晰人声**（突出电影对白）之间自由切换，随时一键回原声，且**绝不覆盖或弄乱你原有的音频设置**。

## Install / 怎么装

Install in one click from the **`mpvhub` Plugin Store** by searching **Night Audio & Clear Voice** (`深夜护耳与人声增强`), or get it bundled in the **mpvhub Official Essentials**, **Cinema HDR**, **Late-Night Cozy Bedside**, or **Low-Power Laptop** Starter Packs.

在 **`mpvhub` 插件商店** 搜索 **深夜护耳与人声增强** 一键安装，或直接选用 **mpvhub 官方精选开箱套装**、**电影原盘 HDR 影院**、**深夜寝室 / 躺床伴侣**、**轻薄本低功耗省电** 套装自动带入。

## Everyday Shortcuts / 日常快捷键

| Key / 按键 | What Happens / 效果 |
| --- | --- |
| `Alt+a` | Cycle sound modes: **Off (Original) → Night Mode → Clear Voice**<br>循环切换音效：**关闭（原声）→ 深夜护耳 → 清晰人声** |
| `Alt+Shift+a` | Turn off immediately and return to original sound<br>一键关闭音效，立即恢复原声 |

> Any shortcut can be customized visually inside `mpvhub`. / 所有快捷键都可以在 `mpvhub` 中直接改键。

## Easy Settings / 常用可调选项

Tweak everything visually right inside **`mpvhub`** — no config files to edit, and changes take effect live while watching.  
所有选项都可以在 **`mpvhub`** 中直接可视化调整，无需手动编辑配置文件，边看片边实时生效：

- **Default startup mode / 默认启动档位**: Start with original sound (default), or open videos directly in **Night Mode** or **Clear Voice**. / 默认原声启动，也可设为开播自动启用 **深夜护耳** 或 **清晰人声**。
- **Night Mode strength / 深夜护耳强度**: Pick **Gentle**, **Balanced** (default), or **Strong** depending on how softly you want loud peaks tamed. / 可选 **轻度柔化**、**均衡护耳**（默认）或 **强力压限**，按环境控制防震耳力度。
- **Voice clarity boost / 人声清晰度增益**: Adjust how strongly spoken dialogue stands out in Clear Voice mode (scale `1`–`9`, default `4`). / 调节清晰人声模式下的对白增强幅度（`1`–`9` 档，默认 `4`）。
- **Keep mode across episodes & notice style / 跨集保持与提示样式**: Keep your sound mode when the next episode starts (on by default), plus customize the notice color and language. / 切换下一集时保留当前音效档位（默认开启），并可自选提示语言与高亮色。

---

<details>
<summary><strong>Technical Details / 技术细节（配置项键名、命令与手动安装）</strong></summary>

### Configuration / 配置项 (`~~/script-opts/night_audio.conf`)

All options support live hot-reload via `mp.options.read_options` without restarting `mpv` (changing `night_strength` in `night` mode or `voice_boost_db` in `voice` mode updates the active audio filter live). Setting `osd_language=auto` follows `mpvhub` Studio's live `user-data/mpvhub-locale` property.

| Option Key | Type / Range | Default | Description |
| --- | --- | --- | --- |
| `default_mode` | `off` \| `night` \| `voice` | `off` | Sound mode applied on startup |
| `night_strength` | `gentle` \| `medium` \| `strong` | `medium` | Compression & normalization strength for `night` mode |
| `voice_boost_db` | integer (`1`–`9` dB, step `1`) | `4` | Mid-range (`2.2 kHz`) dialogue boost in `voice` mode |
| `remember_across_files` | bool (`yes` \| `no`) | `yes` | Keep the current mode across `start-file` transitions (`no` resets to `default_mode`) |
| `osd_language` | `auto` \| `zh-CN` \| `en` | `auto` | OSD language (`auto` follows `user-data/mpvhub-locale` live) |
| `osd_color` | hex color | `#81C784` | OSD highlight color |

### Commands & Managed Keybindings / 命令与托管快捷键

In `mpvhub`, default bindings are managed non-destructively (per-plugin overrides live in `~~/.mpvhub/keybindings.json`).

| Default Key | Command | Notes |
| --- | --- | --- |
| `Alt+a` | `script-message mpvhub-night-audio-cycle` | Cycles `off` → `night` → `voice` |
| `Alt+Shift+a` | `script-message mpvhub-night-audio-off` | Switches directly to `off` |
| *(unbound)* | `script-message mpvhub-night-audio-set <off\|night\|voice>` | Sets a specific mode directly |

### Architecture & Audio Filter Notes / 技术实现与滤镜说明

- Pure Lua L2 script (`scripts/night_audio.lua`), zero subprocesses, zero network access, zero external dependencies (uses `mpv`'s built-in FFmpeg `lavfi` filters); provides virtual slot `slot:mpvhub.night-audio`.
- **Safe isolated filter (`@mpvhub_night_audio`)**: Always attaches and removes only `@mpvhub_night_audio` via `af add` / `af remove`, strictly preserving any existing user or third-party `af` filter chain; also cleans up on `shutdown`.
- **Filter graphs**:
  - `night`: `lavfi=[acompressor=...,dynaudnorm=...]`
    - `gentle`: `acompressor=threshold=-16dB:ratio=3:attack=20:release=250:makeup=2,dynaudnorm=f=150:g=15:p=0.9:m=6`
    - `medium`: `acompressor=threshold=-20dB:ratio=4:attack=15:release=250:makeup=3,dynaudnorm=f=150:g=15:p=0.9:m=10`
    - `strong`: `acompressor=threshold=-24dB:ratio=6:attack=10:release=300:makeup=4,dynaudnorm=f=100:g=11:p=0.9:m=14`
  - `voice`: `lavfi=[highpass=f=85,equalizer=f=2200:t=q:w=1.0:g=<voice_boost_db>,dynaudnorm=f=200:g=15:p=0.9:m=6]`
- Publishes runtime state properties: `user-data/mpvhub-night-audio-mode`, `user-data/mpvhub-night-audio-filter`.

### Manual Installation (Standalone `mpv >= 0.37`) / 原版 mpv 手动安装

1. Copy [`scripts/night_audio.lua`](scripts/night_audio.lua) to `~~/scripts/night_audio.lua`.
2. Copy [`script-opts/night_audio.conf`](script-opts/night_audio.conf) to `~~/script-opts/night_audio.conf`.
3. Add the keybindings to `~~/input.conf`:

```ini
Alt+a script-message mpvhub-night-audio-cycle
Alt+Shift+a script-message mpvhub-night-audio-off
# Optional direct mode binding (off | night | voice):
# Ctrl+Alt+a script-message mpvhub-night-audio-set night
```

### License / 许可证

[MIT License](LICENSE)

</details>
