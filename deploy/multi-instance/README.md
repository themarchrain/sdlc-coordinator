# 多实例隔离部署样例（MySQL + LB + 2 Coordinator + 2 Runner）

测试部署样例：验证"共享 MySQL 状态、双协调器多活、双 Runner 隔离卷"的分布式形态。
单机多容器用于前置验证；跨机部署把 `docker-compose.multi.yml` 拆到两台主机
（各跑一台 Runner + 一个 Coordinator，MySQL 与 LB 独立部署），环境变量注入
地址与凭据，样例内不落真实值。

## 拓扑

```mermaid
flowchart TB
    LB["lb (nginx :80)<br/>单一公网/内网入口"]

    CA["coordinator-a:8080"]
    CB["coordinator-b:8080"]

    DB[("共享 MySQL 状态<br/>平台库 + 控制面库 + 每租户库")]

    RA["runner-a:8081"]
    RB["runner-b:8081"]

    VA[("runner-a-data")]
    VB[("runner-b-data")]

    LB --> CA
    LB --> CB

    CA <--> DB
    CB <--> DB

    CA --> RA
    CA --> RB
    CB --> RA
    CB --> RB

    RA --- VA
    RB --- VB

    style LB fill:#dbeafe,stroke:#2563eb
    style DB fill:#dcfce7,stroke:#16a34a
    style VA fill:#fef3c7,stroke:#d97706
    style VB fill:#fef3c7,stroke:#d97706
```

- 协调器无共享文件卷：平台库、控制面库、租户库全部在 MySQL（按租户分库）。
- 样例 MySQL 使用 8.4、InnoDB、utf8mb4 和 UTC。已有 8.0 数据卷应先在新隔离卷
  验证升级，不要直接用样例切换原数据卷的镜像。
- Runner 各自独占命名卷（`runner-a-data` / `runner-b-data`），不挂共享工作区；
  每个端点最多指派一个租户，由控制面唯一索引与启动校验保证。
- Runner 的授权确认入口指向 LB：任一协调器副本基于共享库裁决当前归属。

远端工作区的实际根目录由各 Runner 的 `AGENT_RUNNER_WORKSPACE_ROOT` 和目录挂载
决定。运行时快照和系统配置 API 不包含工作区路径。修改根目录时，调整 Runner
的环境变量与目录挂载，并重新创建 Runner 容器。Coordinator 始终通过 HTTP 调用
Runner 的工作区操作接口；同机部署也不需要共享目录。多个 Runner 各自挂载独立存储。
系统配置中的 MCP 结果回调地址应填写 Agent 可访问的完整 `/mcp` URL；代码托管平台
的公网 Webhook 接收地址独立配置。

每个 Runner 的依赖缓存根为 `AGENT_RUNNER_CACHE_ROOT`，样例统一使用容器路径
`/app/dependency-cache`。runner-a、runner-b 分别挂载 `runner-a-cache`、
`runner-b-cache`，不共享缓存卷。同一 Runner 的任务共享缓存，容器替换后复用原卷。
临时 HOME、项目 node_modules 和虚拟环境不作为全局缓存保存。
Runner 镜像自带 JDK 8/17/21（默认 21）、Node.js 24、npm、pnpm、Maven、Go 和 Python。
如需检查跨容器缓存复用，执行仓库内 `deploy/tests/runner-cache.sh <image>`。

## 启动

1. 构建镜像（仓库根）：

   ```sh
   docker build -t sdlc-coordinator:latest .
   docker build -t sdlc-agent-runner:latest -f Dockerfile.agent-runner .
   ```

   runner 镜像要求 codex 工具投放（`deploy/agent-runner-runtime/codex-package/`）；
   测试部署可投放测试替身脚本（见下），生产部署投放官方 codex 包。

2. 注入环境变量（占位值仅供本机联调，部署时替换）：

   ```sh
   export MULTI_SECRET=$(openssl rand -hex 32)        # 部署级共享密钥（hex 64）
   export MULTI_SUPERADMIN_USERNAME=superadmin
   export MULTI_SUPERADMIN_PASSWORD='change-me-1'      # 种子超管密码
   export MULTI_MYSQL_PASSWORD='change-me-2'           # MySQL root 密码
   export MULTI_LB_PORT=8090                           # 宿主机 LB 端口
   export MULTI_PORTAL_COOKIE_SECURE=false              # 仅本机 HTTP 联调；HTTPS 部署保持 true
   ```

   `MULTI_SECRET` 是 RESULT_CHANNEL_SECRET（MCP 回传签名）与
   AGENT_RUNNER_INTERNAL_TOKEN（受控工作区通道与执行面）共用的部署级密钥：
   双协调器、双 Runner、LB 之后的全部成员持同一值。缺省时协调器启动即失败。

3. 拉起并验证：

   ```sh
   docker compose -f docker-compose.multi.yml up -d
   curl http://127.0.0.1:8090/healthz      # 进程存活；首次启动会显示 setup_pending
   ```

4. 首次初始化运行配置：用种子超管登录 `http://127.0.0.1:8090/admin/`，
   依次填写 Agent Runner 的模型和凭据，以及 Scheduler 的 MCP 结果回调地址。
   本机样例的回调地址可填 `http://lb:80/mcp`；工作区根由各 Runner 的
   `AGENT_RUNNER_WORKSPACE_ROOT` 和目录挂载配置，不在此向导中填写。
   测试替身 CLI 不调用模型接口，但向导仍要求填写测试用模型和凭据。
   保存并启用后，双 Coordinator 会从共享 MySQL 读取同一配置版本并自动重启。
   必须等 `/readyz` 返回 200，且分别检查双副本的 `/healthz` 都为
   `mode=ready`、同一 `revision`，再执行后续业务操作。`/healthz` 的 200
   只表示进程存活。

5. 初始化业务面（租户开通 + Runner 池登记与绑定）：

   ```sh
   # 超管登录（会话为 http-only cookie）
   curl -c cookies.txt -X POST -H 'Content-Type: application/json' \
        -d '{"username":"superadmin","password":"<MULTI_SUPERADMIN_PASSWORD>"}' \
        http://127.0.0.1:8090/api/portal/auth/login

   # 登记 Runner 实例（返回 runner.id 供下一步绑定）
   curl -b cookies.txt -X POST -H 'Content-Type: application/json' \
        -d '{"name":"runner-a","endpoint_url":"http://runner-a:8081"}' \
        http://127.0.0.1:8090/api/super-admin/runners
   curl -b cookies.txt -X POST -H 'Content-Type: application/json' \
        -d '{"name":"runner-b","endpoint_url":"http://runner-b:8081"}' \
        http://127.0.0.1:8090/api/super-admin/runners

   # 组织绑定 Runner 池：租户 N 的任务轮询 runner-a/b 两台实例
   curl -b cookies.txt -X PUT \
        -H 'Content-Type: application/json' \
        -d '{"runner_ids":[<RUNNER_A_ID>,<RUNNER_B_ID>]}' \
        http://127.0.0.1:8090/api/super-admin/tenants/<TENANT_ID>/runner-assignments
   ```

   单租户联调可以只绑定其中一台 Runner。Runner 池为空或不包含任何空闲
   Runner 时创建组织返回 409 `no_available_runner`；未绑定 Runner 的组织
   不会回退默认端点，必须先通过 Runner 池登记并向组织显式绑定。

## 测试替身 codex（无模型凭据联调）

`deploy/agent-runner-runtime/codex-package/bin/codex` 提供与真实 CLI 同协议
的测试替身（`--version` / `exec` 事件流 / 最终消息文件）。部署前把该脚本放到
投放目录即可构建 runner 镜像；行为经 Runner 环境变量控制：

| 变量 | 取值 | 行为 |
|---|---|---|
| `FAKE_CODEX_MODE` | `success`（默认）/ `fail` / `slow` | 正常 / turn.failed / 挂起指定秒数 |
| `FAKE_CODEX_VERDICT` | reviewer 判决词 | 写进最终消息的 verdict 字段 |
| `FAKE_CODEX_RESULT_JSON` | 完整 JSON | 覆盖最终消息整体 |

## 故障矩阵

```sh
cd deploy/multi-instance
faultsuite/run.sh                       # 全部场景
faultsuite/run.sh coordinator_pause     # 单场景
faultsuite/runner_restart.sh sdlc-agent-runner:YOUR_TAG  # 独立 Runner A11 重启验收
```

`runner_restart.sh` 使用唯一测试容器与命名卷，运行真实 Runner HTTP 执行后验证成功结果保留、强杀时在途执行恢复为 `interrupted`。它保留命名卷作为证据，输出中将 Coordinator 投影收敛标为 `not_covered`。

场景与断言（JSON Lines 落 `faultsuite-results.jsonl`，不依赖人工截图）：

套件会把尚未验证的任务书业务项作为 `not_covered` 写入结果，并在汇总中
单独计数。`smoke_*` 断言只表示进程、容器或连通性正常，不代表在途业务已收敛。

| 场景 | 注入 | 断言要点 |
|---|---|---|
| `coordinator_pause` | `docker pause` 协调器 A 20s | 暂停期间经 B 创建租户；MySQL 中控制面记录与租户库均存在；A 恢复后状态仍在且无异常重启 |
| `coordinator_kill` | `kill -9` 协调器 A | 存活实例全程服务；人工 start A 后恢复 ready |
| `runner_kill` | `kill -9` Runner A | 卷保留重启后健康；另一 Runner 不受影响 |
| `net_block` | 断开 Runner A 容器网络 15s | 协调器存活；恢复后可达 |
| `lb_failover` | `stop` 协调器 B | Portal 会话经 A 仍有效；A 创建租户后 MySQL 中控制面记录与租户库均存在；B 重启回池 |
| `login_shared_state` | 会话查询、注销与错误登录直达 A/B | A/B 的会话授权视图一致，A 注销后 B 拒绝旧会话；10 次错误登录交替经过 A/B 后，两副本均返回 429；限流探针使用一次性不存在用户名 |

当前 shell faultsuite 对 A06 原执行复用与副作用次数、A07 陈旧 owner/generation
栅栏、A08 提交/推送响应丢失、A11 中断结果恢复、A12 不确定执行边界、
A18 MySQL 断连/死锁/锁超时均报告
`not_covered`。这些标记只描述本部署故障套件；相关语义另有 Go 自动化测试，CI
的 `go test ./...` 会运行这些测试，其中 A07、A18 需要 CI 提供的 MySQL：

- A06：`TestA06TakeoverReusesExecutionStartedBeforeCoordinatorExit`，使用 fake
  Runner 验证接管复用原执行，不验证实际多容器交付副作用。
- A07：`TestRemoteDeliveryTakeoverFencesStaleCoordinatorOnMySQL`，MySQL 集成测试。
- A08：`TestRemoteControlledDeliverySurvivesLostCommitResponse`，HTTP 提交响应丢失后
  重试回读同一操作，不重复创建提交。
- A11：`TestRestartRecoveredInterruptedExecutionConvergesThroughCoordinator`，以及
  Runner 的重启恢复测试。
- A12：`TestAcceptedExecutionMissingAfterRunnerVolumeLossRemainsUnknown` 和
  `TestAmbiguousCreateAndRunner404DoNotFailOrRotate`。
- A18：`TestA18MySQLDeadlockErrorIsRetryable`、
  `TestA18MySQLDispatchLockTimeoutDoesNotConsumeAttemptAndRetriesNextDispatch`、
  `TestA18MySQLDisconnectDoesNotDispatch`，均为 MySQL 集成测试。

这些 Go 测试不计入 shell faultsuite 覆盖数；结果文件会同时保留对应的
`not_covered` 记录，避免把单元/集成测试误读成部署故障场景通过。

## 扩缩容

- **加 Coordinator**：复制 `coordinator-a` 服务定义改实例名与日志卷（同一
  MySQL、同一 `RESULT_CHANNEL_SECRET`），加入 nginx upstream，reload 即可。
  多实例无主从之分，调度、事件、恢复、限流全部经共享库竞争收敛。
- **加 Runner**：起容器（独立命名卷、`AGENT_RUNNER_INTERNAL_TOKEN` 同值、
  `AGENT_RUNNER_AUTHORIZATION_URL` 指向 LB），先 `POST /api/super-admin/runners`
  登记新实例并取得 `runner.id`，再用 `PUT /api/super-admin/tenants/<TENANT_ID>/runner-assignments`
  提交包含新 `runner_id` 的完整 `runner_ids` 集合。池内轮询立刻生效，无需重启协调器。
- **缩容 Runner**：先用 `PUT runner-assignments` 从租户池移除该实例（不再接新任务），
  等其上的在途执行收尾且工作区清理完成后再停容器；存在在途执行或未清理工作区时
  解绑会返回 409 `runner_in_use`。
- **缩容 Coordinator**：从 nginx upstream 摘除后 `stop`。注意 LB 探活/摘除
  先于停容器，避免 502 窗口。

本样例按 2 个 Coordinator 计算 MySQL 连接上限：每个进程的平台库、控制面库、
开通库各最多 16 条，全部租户库共享最多 16 条，故两进程最多
`2 × (3 × 16 + 16) = 128` 条。Compose 将 MySQL `max_connections` 设为 200，
给管理连接和其他客户端留出 72 条。扩容 Coordinator 或调高任一非租户池上限前，
先按新副本数重算总量，并同步调整 MySQL 上限及预留量；仅增加副本而不重算容量
可能使新连接被 MySQL 拒绝。

## 停机与 schema 迁移顺序

- **正常停机**：先停 Runner（排空执行），再停 Coordinator，最后停 MySQL。
  Runner 先行是因为在途 CLI 执行只能由其所在 Runner 收尾。
- **schema 迁移**：迁移经 MySQL 全局锁（GET_LOCK）串行化，双协调器同时启动
  只有一个执行迁移、另一个等待；先启动的实例承担迁移。滚动升级顺序：
  1. 先滚动替换全部 `agent-runner` 实例，并逐个验证 `GET /internal/capacity`
     返回 200；
  2. 再逐台替换 Coordinator：停一个协调器 → 替换镜像 → 启动（首个新实例执行
     schema 迁移），确认健康后替换其余；
  3. 升级后在超管 Runner 池确认实例登记与组织绑定。
  降级（新 schema → 旧代码）不在支持范围：先回滚代码再回滚 schema。
- **MySQL 维护**：短暂重启协调器可自愈（连接池重建）；长维护建议全栈停机。

### blocked 任务恢复升级

- 先停 `scheduler/tick` 并确认没有在途执行、结果收口或外部动作，再统一升级
  全部 Coordinator；不要新旧版本混跑。
- 新 schema 会新增恢复相关列/表，迁移前备份平台库和全部租户库。恢复记录不可
  降级复用；旧版本回滚前必须停调度并评估未完成恢复。
- 升级后先验证一个 blocked 任务“资格查询 → 恢复受理 → 新 Run”，再恢复调度。

## 密钥配置

| 密钥 | 注入点 | 说明 |
|---|---|---|
| `MULTI_SECRET`（→ `RESULT_CHANNEL_SECRET`） | 两个协调器 | MCP 回传 token 签名；双实例同值（A 签 B 验），缺省启动失败 |
| `MULTI_SECRET`（→ `AGENT_RUNNER_INTERNAL_TOKEN`） | 两个协调器 + 两个 Runner | 受控工作区通道（/internal/*）、执行面（/api/v1/*）与授权确认；全成员同值 |
| `MULTI_SUPERADMIN_PASSWORD` | 两个协调器 | 种子超管；仅在空库首次启动生效 |
| `MULTI_MYSQL_PASSWORD` | MySQL + 全部成员 | 样例简化为 root 单账号；生产应建最小权限业务账号 |

密钥只从环境注入（`.env` 不入库）；轮换 `MULTI_SECRET` 需滚动重启全部成员
（会话 cookie 与在途回传 token 在旧密钥签发窗口内失效，属预期边界）。
令牌不一致或 Runner 未配置时，受控通道与执行面按 fail-closed 返回 401/503，
协调器把这类派发判为失败并记录原因。升级必须先升级 `agent-runner` 并验证
`GET /internal/capacity` 返回 200，再升级 Coordinator：新 Coordinator 会探测
Runner 容量，旧 Runner 缺少该路由返回 404 会被诊断为拒绝。

## 跨机部署差异

单机样例 → 两台主机的改动点：

1. 每台主机各跑一个 Coordinator + 一个 Runner（compose 只保留本机服务）。
2. MySQL 与 nginx 部署在独立主机或其中一台。拆分 Compose 服务时，移除指向
   本机不存在服务的 `depends_on`，并在私网发布 Coordinator 的 8080 端口和
   Runner 的 8081 端口。两台 Coordinator 必须都能访问两个 Runner 端点。
3. 在各主机注入同一组数据库地址、密钥及可跨机访问的端点；单机部署可省略
   下列地址变量并沿用容器网络默认值：

   ```sh
   export MULTI_MYSQL_HOST=mysql.internal
   export MULTI_MYSQL_PORT=3306
   export MULTI_RUNNER_AUTHORIZATION_URL=http://lb.internal/runner-authorization
   export MULTI_COORDINATOR_A_UPSTREAM=coordinator-a.internal:8080
   export MULTI_COORDINATOR_B_UPSTREAM=coordinator-b.internal:8080
   ```

   Runner 池指派也必须使用两台 Coordinator 都能访问的 Runner 地址。
   nginx 通过 `nginx.conf.template` 读取两个上游变量；两台 Coordinator 与
   两台 Runner 使用同一个 `MULTI_SECRET`，数据库凭据在 Coordinator 上保持一致。
4. 唯一的文件系统边界就在两台 Runner 的数据卷——隔离断言在跨机形态下
   才算真正过界；单机多容器只是前置验证。
5. webhook 与 Portal 入口统一走 LB 公网地址；Runner 之间不需要互通。
