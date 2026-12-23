# `mpvhub/sharpen-lite` — 轻量画面锐化着色器

受 `igv/adaptive-sharpen` 启发的超轻量对比度自适应锐化 GLSL 着色器，采用 `mpv-pkg` 5 阶段结构化着色器声明（`stage: sharpen, order: 10`），确保跨包安装时始终排在 `luma-upscale` 之后执行。
