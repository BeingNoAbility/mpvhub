# Language Listening Assistant (`mpvhub/sub-pause`)

Clean-room MuJS (`.js`) language-learning helper for `mpv >= 0.37`, featuring automatic subtitle-boundary pausing, one-key sentence replay, and blind-listening mode with quick subtitle peek.

面向外语精听与影子跟读的纯脚本学习助手：支持每句字幕结束自动暂停、一键单句复读重播当前或上一句台词，以及盲听隐藏字幕与临时偷看字幕。

## Shortcuts / 快捷键

- `Alt+n`: Toggle subtitle-line auto-pause (`script-message mpvhub-sub-pause-toggle`)
- `Alt+Shift+n`: Resume playback to the next line (`script-message mpvhub-sub-pause-resume`)
- `Alt+p`: Replay the current or previous subtitle sentence (`script-message mpvhub-sub-pause-replay`)
- `Alt+h`: Toggle blind-listening mode (hide/show subtitles while keeping line detection active) (`script-message mpvhub-sub-pause-blind-toggle`)
- `Alt+Shift+h`: Temporarily peek hidden subtitles for a few seconds (`script-message mpvhub-sub-pause-peek`)

## Configuration / 配置项 (`script-opts/sub_pause.conf`)

- `auto-pause`: Enable automatic pause at subtitle boundaries (default `no`)
- `pause-mode`: `end` (pause when a line finishes) or `start` (pause when a new line appears)
- `min-duration`: Minimum subtitle duration in seconds before auto-pause triggers (default `0.25`)
- `osd-color` / `osd-language`: OSD highlight color (default `#5FA8FF`) and message language (`auto` follows `mpvhub` Studio locale live; all `script-opts` changes apply live without restarting `mpv`)
- `blind-mode`: Start with subtitles hidden for blind listening (default `no`)
- `peek-duration`: Seconds to temporarily show subtitles on peek (default `2.5`)
- `replay-padding`: Lead-in seconds before subtitle start when replaying (default `0.05`)
- `toggle-key` / `resume-key` / `replay-key` / `peek-key`: Optional direct key overrides (leave empty to use managed `inputBindings`)
