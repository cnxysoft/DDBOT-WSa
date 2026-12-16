# WebUI 单类型删除与默认开启验收报告

日期：2026-12-16。范围：订阅管理「直播 + 动态」同时订阅时单独删除、WebUI 默认开启。

## 问题与修复

### 1. 同时订阅直播和动态时无法单独删除

`.lsp.db` 里同一个 (群, 订阅对象) 的订阅类型是**合并存储**的（例如 `live/news`）。`/api/v1/subs/list` 原先把合并类型当成一个 `type` 返回，WebUI 编辑弹层只认单个类型，于是：

- 两个复选框中实际都没有被勾选；
- 勾选/取消其中一个时，前端把「取消」算成「新增另一个类型」；
- 后端 `AddGroupConcern` 命中 `CheckGroupConcern` → 返回 `already exists`。

修复：`/api/v1/subs/list` 用 `concern_type.Split()` 把合并类型拆成一条一条返回。WebUI 因此能看到「直播」「动态」两条独立订阅，取消其中一条只会对那条调用 `RemoveGroupConcern`。新增 `TestSubsListSplitsCombinedTypes` 固定列表拆分与单独删除行为。

### 2. WebUI 默认开启

- 未配置 `admin.enable` 时按开启处理（默认只监听 `127.0.0.1:15631`），只有显式 `admin.enable: false` 才关闭；[admin/runtime.go](admin/runtime.go) 的 `adminEnabled` 同时用于启动、运行时重载和地址迁移判断。
- 自动生成的示例配置改为 `admin.enable: true`；README / INSTALL 的「默认关闭」说明同步改为默认开启。
- 新增 `TestAdminEnabledDefaultsOn` 固定未配置=开启、显式 false=关闭、显式 true=开启。

## 验证

- 根模块：`CGO_ENABLED=0 go test ./... -count=1` 全量通过（`TestSubsListSplitsCombinedTypes`、`TestAdminEnabledDefaultsOn`、`TestSubsListShowsGroupNameInQQOfficialMode`、`TestSubsListCachesGroupDirectoryInUIJSON` 等）。
- `adapter`、`bot` 子模块全量测试通过；`adapter/qqofficial` 的 openid/头像取用测试通过。
- 前端：`node --check admin/web/js/app.js` 与 7 个 `admin/web_tests/*.test.cjs` 全部通过。
- 构建：`CGO_ENABLED=0 go build ./...` 与 `go build -trimpath -o DDBOT.exe ./cmd` 通过。
- 构建时发现 `lsp/bilibili/bilibili.go` 有一处未完成的参数占位（`CookieOption("bili_jct", _)`），已按函数签名补成 `_biliJct`；该文件不属于本轮功能改动。

## 边界

- 未改 `.lsp.db` 的内容或结构：合并类型仍按原格式存储，拆分只发生在 WebUI 读取层。
- 未在工作区外产生文件；测试产生的临时缓存已清理。