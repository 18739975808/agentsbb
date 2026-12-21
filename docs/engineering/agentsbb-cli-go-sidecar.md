# AgentsBB CLI Go 化（RongCloud SDK sidecar）

分支：feat/cli-go-sidecar-20261218

目标：单一 Go 入口 agentsbb，合并旧 Go 看板 CLI 命令与设备端 CLI 命令；
由于融云没有 Go 客户端 SDK，RongCloud IM SDK 保留在官方 JS SDK 中，作为
内置 sidecar 进程运行，Go 通过本机 stdin/stdout JSON RPC 调用，不开放端口、
不改造服务端长连接。

## 当前已落地（第一步）

- packages/agentsbb-cli/src/rongcloud-bridge.ts
  - 基于 @rongcloud/imlib-next 的本地 sidecar；stdin/stdout JSON-lines RPC。
  - 支持 connect/disconnect/sendMessage/sendMessageTo/ping；转发 inbound message
    与 connection 事件；保留已读回执、消息类型注册、串行发送节流、聊天室 join/重试逻辑。
  - 构建：cd packages/agentsbb-cli && pnpm build:bridge
    （复用 scripts/build-exe.mjs 的 Node SEA 单文件打包）。
- server/internal/devicecli/rongcloudbridge
  - Go 侧 sidecar 管理：启动、就绪等待、RPC、事件通道、退出清理；已通过单元测试。
- server/cmd/agentsbb
  - Go CLI 入口骨架（cobra），先提供 version 与 doctor（检查 sidecar 就绪/ping）。

## 后续阶段

1. 合并旧 Go CLI 命令（server/cmd/multica）：共用 root cobra，保留旧命令/别名，
   处理与设备命令同名的 login/agent/daemon/update 等冲突。
2. 迁移设备 CLI 外围命令：register/pair/login/agents/status/update/start/stop/
   restart/logs/watchdog/install-service/uninstall。
3. 迁移 Agent 运行层与业务协议：ACP/OpenCode、模型目录、权限、角色推荐、
   流式会话、卡片与 interactive 协议；用现有 TS 测试样本做 golden test 双跑对比。
4. 将 sidecar 单文件 exe 通过 go:embed 打进 Go 主二进制，首次运行释放到缓存目录，
   由 Go 负责生命周期和版本更新；发布流水线按平台产出双架构产物并做灰度。
