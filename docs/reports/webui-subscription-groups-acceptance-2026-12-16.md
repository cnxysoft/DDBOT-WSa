# WebUI 订阅分组与官方群信息展示验收报告

日期：2026-12-16。范围：WebUI「订阅管理」在 QQ 官方机器人模式下的群信息展示与统一管理。

## 需求与结果

| 需求 | 结果 |
| --- | --- |
| 官机模式显示内部群序号，同时显示对应群名称与群头像 | 每个群条目头显示 `内部群号 <code>` + 群名称 + 头像；群号本身保持原值不变 |
| 通过内部群号取群聊 OPEN_ID，再展示名称/头像 | 适配器群清单 `GroupInfo` 暴露 `OpenID` / `Avatar`；WebUI 用内部群号查询并展示，openid 摘要显示在条目信息里（完整值在 title 中） |
| 同一个群号下的订阅放在一个大条目内，方便统一管理 | 订阅按内部群号分组，一个群一个卡片：条目头可折叠/展开，内部逐条列出平台、ID、名称、类型与编辑/删除 |
| 不要动 `.lsp.db` 的内容和数据库结构，不要在 `.lsp.db` 里存 openid | 未修改任何 `.lsp.db` 读写或结构；群号仍是订阅唯一主键 |
| 群 ID ↔ OPEN_ID 对照表写入 `ui.json` | 新增 `ui.json` 的 `groups` 字段（`{"<内部群号>": {"openId","name","avatar"}}`），保存外观设置时保留该缓存 |

## 实现要点

- `adapter/interface.go`：`GroupInfo` 增加 `OpenID`、`Avatar`（只读展示字段）。
- `adapter/messenger.go`：群列表/群信息透传 `OpenID`、`Avatar`。
- `adapter/qqofficial`：群记录在内存中缓存头像；群信息接口若返回 `group_avatar` / `group_avatar_url` / `group_icon` 则记录，**不写入官方状态文件**；`GetGroupList` / `GetGroupInfo` 带出 openid 与头像。
- `admin/ui.go`：`ui.json` 增加 `groups` 展示缓存；`handleUISave` 只更新外观字段，保留群缓存；缓存只在值变化时原子写盘。
- `admin/server.go`：`SubInfo` 增加 `groupOpenId`、`groupAvatar`、`official`；`/api/v1/subs/list` 在官机模式下用内部群号解析名称/头像/openid，并回写 `ui.json` 缓存。
- `admin/web`：订阅列表改为按群分组的卡片；官机条目显示头像 + 群名称 + 内部群号 + openid 摘要，非官机只显示群号；条目头折叠/展开，订阅行点击即编辑，保留编辑/删除按钮。

## 验证

- `adapter` 模块：`go test ./... -count=1` 通过；新增 `TestGroupInfoExposesOpenIDAndAvatar` 覆盖内部群号 → openid / 名称 / 头像。
- 根模块：`CGO_ENABLED=0 go test ./... -count=1` 全量通过；新增 `TestSubsListShowsGroupNameInQQOfficialMode`（官机/非官机展示）与 `TestSubsListCachesGroupDirectoryInUIJSON`（ui.json 缓存、保存外观不丢群缓存）。
- 前端：`node --check admin/web/js/app.js` 通过；`admin/web_tests/subs_groups.test.cjs` 覆盖分组、头像回退、官机/非官机条目渲染，3 项通过；其余 6 个既有前端测试通过。
- 构建：`CGO_ENABLED=0 go build ./...` 与 `go build -trimpath -o DDBOT.exe ./cmd` 通过；`adapter`、`bot` 子模块构建与 `go vet` 通过。

## 边界

1. QQ 官方群信息接口不保证返回群头像；接口返回头像 URL 时直接显示，否则用群名称首字与稳定色生成占位头像（不请求外部资源）。
2. `ui.json` 只是展示缓存：清掉它不影响订阅，下一次打开订阅列表会重新写入；openid 不会进入 `.lsp.db`，也不会改变官方状态文件格式。
3. 非官机模式仍只显示群号，不解析群名称/头像。
4. 本轮使用本地测试与模拟群信息接口，未使用真实官方群账号做浏览器视觉验收。
