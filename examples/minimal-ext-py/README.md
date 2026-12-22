# Minimal `ext-v1` Extension Example (Zero-Dependency Python, <100 LOC)

[`ext_demo.py`](ext_demo.py) 是一个不到 100 行、**零第三方依赖**（纯 Python 3 标准库）的完整 `mpvhub` `ext-v1` 扩展参考实现，演示了：

- 跨平台 `tcp` 回环传输（`127.0.0.1:0` + 64 位 hex `rpcSecret` + `Authorization: Bearer` 恒定时间校验）
- `role: "extension"` 启动写一次、退出删一次注册生命周期
- Admin 固定规范路由（`GET /ext/v1/ping`、`GET /ext/v1/admin/schema`、`POST /ext/v1/admin/tune`、`POST /ext/v1/admin/action`、`POST /ext/v1/admin/validate` 返回非 JSON `.conf` `renderedText`、`POST /ext/v1/admin/reload`）
- Companion 副屏双原语（`browser` 带 `initialLoad: true` 歌词列表跳转 + `controls` 实时微调）

## 3 条命令本地验证

```bash
# 1. 启动极简扩展（可传入真实 mpv PID；省略时默认使用自身 PID 便于离线测试）
python3 examples/minimal-ext-py/ext_demo.py &
EXT_PID=$!

# 2. 使用 mpvhub ext-check 验证全部 ext-v1 契约项
mpvhub ext-check example/lyrics-demo

# 3. 校验清单格式（纯 Go 严格模式）
mpvhub-regtool lint --draft examples/minimal-ext-py/manifest.yaml

kill "$EXT_PID"
```

完整协议细节见 [../../docs/ext-v1-spec.md](../../docs/ext-v1-spec.md) 与 [../../docs/plugin-dev-guide.md](../../docs/plugin-dev-guide.md)。
