# Minimal `ext-v1` Extension Example (Zero-Dependency Python + `mpvhub ext-serve`)

[`ext_demo.py`](ext_demo.py) 是一个零第三方依赖（纯 Python 3 标准库）、基于 `mpvhub ext-serve` 托管的完整 `ext-v1` 扩展参考实现，与同目录 [`manifest.yaml`](manifest.yaml) 保持 100% 字段与名称对齐，演示了：

- 零跨平台生命周期样板：`mpvhub ext-serve` 自动托管 `0600` 传输注册文件、Windows Job Object / Unix 进程组子进程树回收以及 mpv IPC/PID 看门狗（含 Windows `os.replace` 共享冲突重试）
- `GET /ext/v1/health` 单一真相发现（含 `displayName` + `displayNameL10n`）+ `Authorization: Bearer` 恒定时间鉴权 + `X-Mpvhub-Locale` 本地化
- Admin 扁平 `fields[]` + `groups[]`、严格单调 `clientSeq` 乱序丢弃（`stale: true`）、保注释与未知键的 `.conf` `renderedText` 校验渲染，以及读取 `configPath` 落盘热重载的 `POST /ext/v1/admin/reload`
- Companion 中立原语（`browser` + `controls`、全线统一 `key`、`{revision, state}` 防竞态信封）

## 3 条命令本地验证

```bash
# 1. 通过 mpvhub ext-serve 启动极简扩展（可传入真实 mpv PID 与 socket）
mpvhub ext-serve --mpv-pid $$ -- python3 examples/minimal-ext-py/ext_demo.py &
SERVE_PID=$!
sleep 1

# 2. 使用 mpvhub ext-check 验证全部终局 ext-v1 契约项
mpvhub ext-check example/lyrics-demo

# 3. 校验清单格式（纯 Go 严格模式）
mpvhub-regtool lint --draft examples/minimal-ext-py/manifest.yaml

kill "$SERVE_PID"
```

完整协议细节见 [../../docs/ext-v1-spec.md](../../docs/ext-v1-spec.md) 与 [../../docs/plugin-dev-guide.md](../../docs/plugin-dev-guide.md)。
