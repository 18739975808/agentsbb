# Secret 存放、读取边界与轮换手册（rc-hub · A4）

> 2026-12-22 · 虾说研发小英 · 配套 A1–A3 契约与供应 SOP。
> 相关文档：
> - `docs/engineering/2026-12-22-claw-app-session-init-contract.md`
> - `docs/engineering/2026-12-22-claw-app-client-provisioning.md`（A2 SOP）
> - `docs/engineering/2026-12-22-rc-hub-server-prerequisites.md`

本文明确 rc-hub / 外部应用接入涉及的 secret 存放位置、读取边界、轮换演练、紧急吊销、审计责任人与告警建议。**明文 secret 永不入库、不入仓、不进日志/工单/聊天/截图。**

## 1. 数据流与存放边界总览

| Secret / 凭据 | 明文存放位置 | agentsbb 持久化形态 | 读取方 / 读取路径 | 边界结论 |
| --- | --- | --- | --- | --- |
| 融云（RongCloud）AppSecret | 仅融云控制台 + `channel_installation` 封存时的 env（`seed-rc` 的 `RC_APP_SECRET` 临时环境变量 / secret manager） | `channel_installation.config.app_secret_encrypted`（secretbox 密文，base64；解密主密钥 `MULTICA_RONGCLOUD_SECRET_KEY` 来自环境变量/secret manager） | agentsbb server 的 `internal/integrations/rongcloud` 在进程内用 secretbox 解密，仅用于服务端调用融云 API / 校验 webhook 签名 | **AppSecret 不入明文库、不下发前端/CLI、不进日志**；`GET /api/config/rongcloud` 仅返回 `{"appKey":"..."}`（已核对 `GetRongCloudConfig`，`rongcloud_handler.go:20-27`），不返回 AppSecret |
| 璇玑（Xuangene）应用凭据 `X-App-Secret` | secret manager；经部署环境变量注入璇玑 server 的 `XUANGENE_AGENTSBB_APP_SECRET` | `claw_app_clients.app_secret_hash = sha256(secret)`（64 位小写 hex），**不存明文** | 璇玑 server 携 `X-App-Id` + `X-App-Secret` 调 agentsbb；agentsbb `clawAppAuth` 实时读库并以常数时间比较 `sha256(secret)` | `claw_app_clients` 只有 hash；轮换即原地替换该行 hash；旧 secret 在 UPDATE 提交后立即失效（无双 secret） |
| agentsbb 窗口登录票据 | 仅一次性返回给调用方 | `im_web_login_sessions.ticket_hash = sha256(ticket)`；不存明文票据 | 票据兑换接口按 `ticket_hash` 校验 | 票据响应 `Cache-Control: no-store`（`session/init` 与 `web-login-ticket` 均带）；票据不写日志 |
| RongCloud secretbox 主密钥 `MULTICA_RONGCLOUD_SECRET_KEY` | 环境变量 / secret manager（self-host 由 `docker-compose.selfhost.yml` 从 `.env` 映射进 backend） | 不落库 | agentsbb 启动/`seed-rc`/`backfill-friends`/`retire-legacy-nodes` 读取用于封存/解密 `channel_installation` 密文 | 属于部署级密钥；缺失时融云集成关闭（`LoadKey` 失败按未配置处理），不得随意更换 |
| 统一登录相关环境变量（`UNIHUB_APP_ID`、`UNIHUB_CLIENT_SECRET`、`UNIHUB_OIDC_REDIRECT_URI`、`UNIHUB_EXCHANGE_URL`、`UNIHUB_LOGIN_URL`、`BENMA_ASSERT_SECRET`） | secret manager / 部署环境变量；`.env.example` 仅列变量名与空值示例 | 不落库 | agentsbb server 进程读取 | `UNIHUB_CLIENT_SECRET`/`BENMA_ASSERT_SECRET` 禁止下发前端；`.env.example` 不含生产值 |

### 读取边界硬规则

1. **数据库**：`claw_app_clients` 只允许出现 `sha256` hash（长度 64 的小写 hex）；`channel_installation` 只允许 secretbox 密文 `app_secret_encrypted`；票据只存 `ticket_hash`。禁止任何明文 secret/token 入库。
2. **接口**：`GET /api/config/rongcloud` 只返回 `appKey`（`GetRongCloudConfig` 返回 `map[string]string{"appKey": appKey}`）；CLI / 前端 / 客户端仅通过该接口拿 `appKey`，绝不接触 AppSecret。
3. **日志与指标**：401/403/429、建号/DB/mint 失败只记录脱敏字段（`appId` 仅合法模式、`result`、`status`/`code`、`durationMs`、错误码），**不含** `X-App-Secret`、token、完整 `externalUserId` 或完整 `userId`；成功路径不写 info 日志。指标标签 `result` 为闭集（`created`/`existing`/`bad_request`/`unauthorized`/`forbidden`/`rate_limited`/`server_error`），不含 appId/userId 等可变标识（避免高基数与泄露）。
4. **仓库**：`.env.example` 仅空值/变量名；脚本 stdout 输出明文 secret 时只能重定向到 secret manager 或仓库外权限 600 文件，并及时清理。

## 2. 轮换演练步骤（引用 A2 SOP）

所有生产 DB 变更需审批，先在 staging 完整演练并留档；脚本与 SQL 细节见 `docs/engineering/2026-12-22-claw-app-client-provisioning.md` §4.3 / §4.4 / §5。

### 2.1 璇玑应用凭据 `claw_app_clients(app_id=unihub)` 轮换（主流程，复用 A2 SOP）

1. **前置**：审批窗口、执行人/回滚人确定；确认 `DATABASE_URL` 指向目标环境；确认璇玑侧 `XUANGENE_AGENTSBB_APP_SECRET` 的更新方式与窗口；把旧 secret 在 secret manager 保留供回滚（不写入仓库）。
2. **演练核验**：`APP_ID=unihub scripts/claw-app-client.sh verify` 记录初始 `status/rate_per_min/last_used_at`（不打印明文）。
3. **执行轮换**（仅更新显式传入字段，避免环境默认值覆盖生产配置）：
   ```bash
   DATABASE_URL='postgres://...' APP_ID=unihub \
     scripts/claw-app-client.sh rotate > /run/secrets/unihub_app_secret.new
   chmod 600 /run/secrets/unihub_app_secret.new
   ```
   （如需同时调整 name/rate-per-min 才额外显式带 `--name` / `--rate-per-min`；旧 secret 在 UPDATE 提交后立即 401。）
4. **同步消费端**：立即把新 secret 导入 secret manager 并更新璇玑部署环境 `XUANGENE_AGENTSBB_APP_SECRET`，滚动重启/发布。
5. **验证**：`verify` 确认行仍 `active`；用新 secret 调一次 `POST /api/claw/app/session/init` 返回 200 且 `last_used_at` 更新；用旧 secret 调应返回 401 `应用凭据无效`；观察 401/403/429 指标无异常（`multica_claw_app_session_init_total`、`multica_claw_app_session_init_rate_limited_total`）。
6. **回滚**（窗口内旧 hash 出问题）：从 secret manager 取旧 secret，按 A2 SOP §4.4 执行 `rollback` 并同步把璇玑 `XUANGENE_AGENTSBB_APP_SECRET` 切回旧值，再 `verify` + init 冒烟确认新 secret 返回 401。`rollback` 要求目标行 `status=active`。
7. **收尾**：清理仓库外临时明文文件；记录审计字段（环境、动作、执行人、审批人、`updated_at`、`status`、`rate_per_min`；不记明文）；旧 secret 在 secret manager 保留 ≥7 天或按安全策略退役。

### 2.2 融云 AppSecret 轮换（channel_installation）

1. 在融云控制台生成/启用新 AppSecret，旧值按融云控制台策略停用/保留窗口。
2. 准备 `MULTICA_RONGCLOUD_SECRET_KEY`（当前主密钥）与数据库连接，使用 `seed-rc` / 既有运维流程读取新 `RC_APP_SECRET`，将新 AppSecret 用 secretbox 重新封存并更新 `channel_installation.config.app_secret_encrypted`（不要写明文到 SQL/工单/仓库）。
3. 滚动重启 agentsbb server，使服务内凭据加载最新密文；用受控请求验证融云 API 调用与 webhook 验签正常，检查 `rongcloud` 相关错误日志无新增。
4. 若需轮换 secretbox 主密钥 `MULTICA_RONGCLOUD_SECRET_KEY`：当前没有在线 rekey 接口，必须先离线用新密钥重新封存**所有**存量 `channel_installation` 密文，再统一切换环境变量；在无法确认全部密文已重封前不要单独更换 env，否则融云集成解封失败会关闭/报错。

### 2.3 部署环境变量（`UNIHUB_*` / `XUANGENE_AGENTSBB_APP_SECRET`）

- 只通过 secret manager / 部署平台密钥通道更新，不写入仓库；更新后按发布流程滚动重启，验证统一登录 302/回调链与 init 冒烟，观察 401/403/429 与 `unihub` identities 计数。
- 演练以 staging 先行，生产仅在同窗口内切换；`.env.example` 永远保持空值示例。

## 3. 紧急吊销

| 场景 | 立即动作 | 后续 |
| --- | --- | --- |
| 璇玑 `X-App-Secret` 泄露 / 滥用 | 审批后立即 `rotate` 生成新 hash 并同步璇玑 secret（最干净）；若无法同步或要紧急止损，按审批执行 `UPDATE claw_app_clients SET status='disabled', updated_at=now() WHERE app_id='unihub' RETURNING app_id;`（后续调用 403 `应用凭据已停用`），不要用 `rotate`/脚本覆盖停用状态 | 排查 401/403/429 与日志（合法 appId 维度）、评估影响面；恢复需审批把 status 改回 `active` 并轮换新 secret；审计记录 |
| 融云 AppSecret 泄露 | 在融云控制台立即吊销/重置 AppSecret，按 §2.2 用新值重新封存并更新 `channel_installation`，滚动重启；期间可临时停用相关入口 | 排查异常调用/签名验证日志；必要时同时轮换 `MULTICA_RONGCLOUD_SECRET_KEY` 并离线重封全部密文 |
| `MULTICA_RONGCLOUD_SECRET_KEY` 泄露 | 视为所有 `channel_installation` 密文需视为可能泄露；按 §2.2 离线重封全部密文并切换新主密钥，同时轮换融云 AppSecret | 在主密钥切换完成前不要只删旧 env；记录审计与影响范围 |
| 一次性登录票据泄露 | 一次性票据只存 hash 且有 TTL（5 分钟），无需数据库明文清理；如有异常按部署回滚/调查 | 确认接口 `Cache-Control: no-store` 生效；排查日志/Referer 泄露路径 |
| 统一登录 `UNIHUB_CLIENT_SECRET`/`BENMA_ASSERT_SECRET` 泄露 | 在对应平台/密钥管理立即轮换，更新部署 secret 并重启；`UNIHUB_CLIENT_SECRET` 严禁下发前端 | 复核 302/回调与验签；审计访问日志 |

> 注：当前 `claw-app-client.sh` 提供 `provision`/`verify`/`rotate`/`rollback`，没有 `disable` 子命令；紧急 `status='disabled'` 需审批后走 SQL，并记录执行人。

## 4. 审计与责任人

| 角色 | 职责 |
| --- | --- |
| 研发/交付执行人（虾说研发小英） | 维护契约/脚本/本文档；执行 staging 演练；生产变更按审批执行或提供命令；不记录明文 |
| 运维/平台负责人（用户/运维） | 管理 secret manager、部署环境变量与滚动发布；审批生产 DB/密钥窗口；保留旧 secret 与访问审计 |
| 璇玑对接人/负责人 | 确认 `XUANGENE_AGENTSBB_APP_SECRET` 更新方式、窗口与冒烟账号；同步检查客户端退避/缓存 |
| 安全/审批人 | 审批轮换/吊销/主密钥变更；复核审计记录与最小权限；退役旧 secret |
| DBA/变更审批 | 审批 `claw_app_clients` / `channel_installation` 生产变更；确保不留明文 |

**审计记录最小字段**：时间（UTC）、环境、动作（provision/rotate/rollback/disable/rekey）、`app_id`、执行人、审批人、结果（成功/失败）、`updated_at`、`status`、`rate_per_min`；**禁止**记录 secret 明文/完整 hash 之外的凭据、token、完整 `externalUserId`/`userId`。日志与指标按 A4 脱敏约束输出。

## 5. 告警建议（Prometheus / 日志 / DB 巡检）

A4 已暴露指标：
- `multica_claw_app_session_init_total{result}`（闭集：`created`/`existing`/`bad_request`/`unauthorized`/`forbidden`/`rate_limited`/`server_error`）
- `multica_claw_app_session_init_duration_seconds{result}`
- `multica_claw_app_session_init_rate_limited_total`（429 专用）

建议规则（阈值先作为基线，联调后按真实流量校准）：

1. **401/403 突增**：
   - `sum(rate(multica_claw_app_session_init_total{result="unauthorized"}[5m]))` 较 7 天基线突增（例如 >3x 或绝对值 >0.5/s 持续 5m）；同时 `result="forbidden"` 出现持续非零（>0 持续 5m）。检查凭据错配/轮换窗口/禁用应用或账号，结合脱敏日志中的合法 `appId` 定位；避免告警文本输出链路标识。
2. **持续 429**：
   - `increase(multica_claw_app_session_init_rate_limited_total[5m]) > 0` 持续 10m，或 429 占 init 总量 >5% 持续 10m；按 A2 SOP §6 核查 `rate_per_min` 与璇玑是否缓存/single-flight，禁止客户端重试风暴。
3. **mint / 5xx 失败率**：
   - `sum(rate(multica_claw_app_session_init_total{result="server_error"}[5m])) / sum(rate(multica_claw_app_session_init_total[5m])) > 1%` 持续 5m（或绝对值 >0）；同时观察 `duration_seconds` p95 飙高（例如 >2s）；排查融云未配置/mint 失败/DB 异常，日志按脱敏字段查错误码。
4. **`last_used_at` 长时间不变**：
   - 预期有流量的时段，DB/巡检查询 `SELECT app_id, last_used_at, now() - last_used_at AS age FROM claw_app_clients WHERE app_id='unihub' AND status='active';`，`age > 15m`（或业务约定的窗口，例如 >1h）告警；先看是否 401/429 挡住了请求或璇玑客户端缓存过长，再做受控冒烟。
5. **`unihub identities` 异常增长**：
   - `SELECT count(*) FROM claw_app_identities WHERE app_id='unihub';` 定时巡检（如每 5–10 分钟），日增幅超过基线/预期（例如 >20% 或绝对增量突增）告警；结合 `result="created"` 的速率与 `duration` 排查刷号/误调用；增长异常时按 §3 评估是否禁用/轮换。
6. **后续 `rotate-token` 审计事件**：
   - A1.3 `rotate-token` 当前仅设计、未实现；后续实现时必须同时产生审计事件（建议字段：时间、appId、操作者/来源、旧/新 hash 指纹或版本、结果、请求 ID，不含 secret/token 明文），告警建议为：出现 `rotate-token` 非预期调用/失败、或单应用短时间多次轮换（例如 5 分钟内 >2 次）即告警并核对审计；在功能实现前该规则仅占位，不产生指标。
7. **可选辅助**：`multica_claw_app_session_init_duration_seconds{result}` p95 > 2s 持续 5m 告警；所有告警注释/通知中不得包含 secret、token、完整 `externalUserId`/`userId`。

## 6. 附：核对记录

- `GetRongCloudConfig`（`server/internal/handler/rongcloud_handler.go:20-27`）：未配置返回 403 `rongcloud_not_configured`；已配置时仅 `writeJSON(200, map[string]string{"appKey": appKey})`，**不返回 AppSecret**。
- `claw_app_clients` 存储 `app_secret_hash`（sha256 hex）；`clawAppAuth` 用 `subtle.ConstantTimeCompare` 比较 sha256(请求 secret) 与库内 hash。
- `channel_installation` 的 `app_secret_encrypted` 由 secretbox（密钥 `MULTICA_RONGCLOUD_SECRET_KEY`）封存/解封。
- 本文件不包含任何真实 secret/token；示例值均为占位。
