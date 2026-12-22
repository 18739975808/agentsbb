# main backend-tests 既有失败基线（跟踪记录）

> 记录时间：2026-12-22 · rc-hub server 交付配套记录
> 结论：main 基线存在 81 个既有失败测试（4 个包），PR #4 同步复现且失败集合完全一致；**不阻塞 PR #4**，另立任务修复，责任人与排期待定。
> 备注：clawmessenger/agentsbb 与 fork 18739975808/agentsbb 的 GitHub issue 接口均返回 HTTP 410（仓库未启用 issues），因此以本文档在 `feat/rc-hub-server-a4` 分支记录。

## 1. 对比对象

- main 基线：`f18b064714537be977060f95e345aba04b6d05fb`，CI run `50983686553`，`backend-tests` = failure。
- PR #4 head：`b6f17ba6144096834e38490ec6905b144b93c7f3`，CI run `51061674425`，`backend-tests` = failure。
- PR #4 证据评论：https://github.com/clawmessenger/agentsbb/pull/4#issuecomment-7952161112

## 2. 失败集合对比

```text
main failed tests: 81 ours: 81
identical sets: True
new in ours: []
only in main: []
pr-scoped failed tests: []
main pkgs:  [('github.com/multica-ai/multica/server/cmd/migrate', ...), ('.../internal/handler', ...), ('.../internal/integrations/rongcloud', ...), ('.../internal/quota', '600.062s')]
ours pkgs:  [('github.com/multica-ai/multica/server/cmd/migrate', ...), ('.../internal/handler', ...), ('.../internal/integrations/rongcloud', ...), ('.../internal/quota', '600.041s')]
```

失败包（两边一致，4 个）：

- `github.com/multica-ai/multica/server/cmd/migrate`
- `github.com/multica-ai/multica/server/internal/handler`
- `github.com/multica-ai/multica/server/internal/integrations/rongcloud`
- `github.com/multica-ai/multica/server/internal/quota`

代表失败：

- `quota.TestCheckConcurrentNoOversell`：`panic: test timed out after 10m0s`，整个 `internal/quota` 包 600s 超时。
- `internal/integrations/rongcloud`：既有 `WARNING: DATA RACE`；`503 CREATE_ROUNDTABLE_RECOVERABLE`；`expected claw-domain actor with mirror row, got {...}` 等讨论圆桌相关断言失败。
- `internal/handler`：既有 discussion / roundtable / role sync / dispatch 等用例失败（如 `TestChatroomHostNodeIDDegradesToEmptyString`、`TestDiscussion*`、`TestRoleSync*`、`TestSetup*`）。
- `cmd/migrate`：既有失败（PR #4 未改迁移文件）。

失败测试名中不含 PR #4 相关用例（命中数为 **0**）：`TestClawAppInitSession*`、`TestClawAppWebLoginTicket*`、`TestUnified*`、`TestVerifyBenma*`、`TestExchangeUnihub*`、`TestUnihub*`、`TestClawLogin*`、`TestClawRegister*`。

## 3. PR 改动范围证明

`git diff --name-only origin/main..HEAD`（PR #4，13 个文件）未包含 `server/cmd/migrate`、`server/internal/integrations/rongcloud`、`server/internal/quota`；`server/internal/handler` 仅改动 `claw_app_access.go/_test.go`、`claw_unified_identity.go/_test.go`，失败用例均为 main 既有的 discussion/roundtable 等测试。

PR 本地相关验证通过：

```text
cd server && go test ./internal/handler -run 'TestClawApp|TestVerifyBenma|TestUnified|TestExchangeUnihub|TestUnihub' -count=1
ok  	github.com/multica-ai/multica/server/internal/handler	3.863s
bash scripts/claw-app-client.test.sh
claw-app-client.test.sh: ok
cd server && go build ./...
exit=0
```

## 4. 处理约定

- **不阻塞 PR #4** 合入（小王裁决：接受后端既有失败、不等待 baseline 修复）。
- 另立任务修复 main 既有失败；**责任人与排期待定**。
- 不在本 PR 中扩大文件范围或修改上述既有失败。
- 原始日志：GitHub Actions run `50983686553` / `51061674425` 的 `backend-tests` job。
