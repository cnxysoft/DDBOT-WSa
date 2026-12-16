# 接入方式热切换验收报告

日期：2026-12-16。范围：WebUI 首次初始化向导与配置页切换 `adapter.mode`（OneBot 11 / Satori / QQ 官方）。

## 本轮结果

首次启动的欢迎页默认配置是 `onebot-v11`。此前在向导里改选 QQ 开放平台后保存会失败：配置事务的最后一位资源参与者 `prepareBotConnection` 进入适配器门面时，`ReloadableAdapter.PrepareReload` 以「协议或机器人身份不能在线变化」拒绝整个保存，用户被留在欢迎页。现在：

- `adapter.mode` 可以在线切换：旧协议连接停止后启动新协议实例，Messenger 与事件订阅保持不变，不需要重启进程。
- 同协议重连仍继承 ID 映射、消息缓存、被动回复账本与发送序号；跨协议切换不继承这些协议私有状态，QQ 官方按自己的状态文件重新加载。
- 候选协议启动失败（例如 QQ 凭据无效、网关不可达）时，回滚会重建原协议连接，保存返回 400 且不写文件；修复后可重试，无需重启。
- 机器身份闸保持不变：跨 QQ AppID、OneBot / Satori 换账号仍被拒绝；`qqofficial.state-file` 仍是需重启字段。

## 实现要点

| 位置 | 变更 |
| --- | --- |
| `adapter/reload.go` | `PrepareReload` 把 `name` 不同视为协议切换：跳过同协议的状态接管与身份校验，只校验候选适配器的协议名；`restore` 仅在重建实例与旧实例同协议时接管状态 |
| `bot/bot/reload.go`、`runtime_reload.go` | 复用现有连接参与者；参与者名称去掉「协议须保持一致」的限制 |
| `admin/setup.go`、`admin/server.go` | 向导与配置页保存路径不变，候选快照里带上新 `adapter.mode` 后由上述参与者在线应用 |
| `admin/web/*` | 向导与配置页文案改为「切换接入方式会在线替换连接」，并说明订阅里的群号/账号仍按原协议保存 |
| `docs/config-hot-reload.md` | 支持矩阵与连接边界同步 |

## 验证

- `adapter` 模块：`go test ./... -count=1` 通过；`go test -race ./ -run TestAdapterReload -count=1` 通过。
- `bot` 模块：`go test ./... -count=1` 通过；新增 `TestAdapterReloadSwitchesBetweenOneBotAndQQOfficial` 使用真实 OneBot 监听与本地 HTTP/WebSocket 模拟 QQ 网关，覆盖 onebot-v11 → qqofficial → onebot-v11、无效 AppSecret 回滚、回滚后再次切换；`-race` 通过。
- 根模块：`CGO_ENABLED=0 go test ./... -count=1` 全量通过；新增 `TestSetupSwitchesAdapterModeThroughReload` 固定向导候选快照与「无需重启」的保存响应。
- `CGO_ENABLED=0 go vet ./...`（根、`adapter`、`bot` 三个模块）通过；`gofmt` 无差异；`node --test admin/web_tests/*.test.cjs` 通过。

## 使用边界

1. 跨协议切换不迁移订阅数据。订阅里的群号/账号按原协议写入，切到新协议后可能需要重新建立；需要保留历史数据时，应回到原协议或另建工作目录。
2. 跨 QQ AppID、OneBot / Satori 换账号仍被拒绝；QQ 状态文件路径变更仍显示需重启。
3. 候选连接失败时会尝试恢复原连接；旧服务同时不可用时恢复也可能失败，日志会记录错误，可再次保存重试。
4. 本轮使用本地 HTTP/WebSocket 服务模拟 QQ 网关，未使用真实平台账号扫码，未做浏览器视觉验收。
