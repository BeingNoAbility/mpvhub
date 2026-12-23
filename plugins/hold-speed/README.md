# Hold to Fast-Forward (`mpvhub/hold-speed`)

Press and hold a key to temporarily jump to 2x–3x playback speed, then release to return immediately to your previous speed—just like modern streaming apps.

长按快捷键临时开启 2x/3x 倍速快进，松手瞬间恢复原倍速；支持自定义倍速倍率、长按判定阈值、短按回退动作与柔彩 OSD 提示。

## Shortcuts / 快捷键

- `Alt+RIGHT` (hold / 长按): Temporarily fast-forward; release to restore original speed (`script-binding hold_speed/hold`, `mode: hold` managed binding)
- `Alt+Shift+RIGHT`: Cycle hold-speed preset `1.5x → 2.0x → 2.5x → 3.0x` (`script-message mpvhub-hold-speed-cycle`)
- Optional `script-message mpvhub-hold-speed-toggle`: Toggle latched fast-forward mode for one-handed use

## Configuration / 配置项 (`script-opts/hold_speed.conf`)

- `hold_speed`: Temporary speed multiplier while holding (default `2.0`)
- `hold_threshold_ms`: Milliseconds to hold before activating (default `180`; set `0` for instant activation)
- `short_press_action`: Action on quick tap (`none`, `seek_forward`, `toggle_pause`)
- `show_osd` / `osd_color` / `osd_language`: Toggle and customize the OSD accent color and language (`osd_language=auto` follows `mpvhub` Studio locale live; all `script-opts` changes apply live without restarting `mpv`)
- `hold_key`: Optional extra custom key binding (leave empty to use managed `Alt+RIGHT`)
