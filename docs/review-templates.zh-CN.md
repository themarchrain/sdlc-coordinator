# 审查模板（部署后）

[English version](review-templates.en.md)

本文说明审查模板功能的行为、默认状态、文件契约和升级顺序。它面向已部署 Coordinator 的超级管理员与租户管理员，不是完整部署手册，也不介绍 AI Provider 或 Runner 安装。

## 这个功能解决什么

Coordinator 的 Reviewer run 默认使用内置审查指令。审查模板允许管理员把一套可版本化的审查方法（一份 `SKILL.md` 加若干参考文件）挂到仓库上，让该仓库的 Reviewer run 在派发时读取这套方法。

模板只影响 Reviewer run 的审查口径，不改变结果提交流程：结果 schema、MCP 提交方式和写回链路都与无模板时一致。

## 默认状态与开关

审查模板由一个全站开关控制，**默认关闭**。开关关闭时：

- 模板管理接口对租户管理员返回不可用，前端隐藏模板入口；
- 仓库不能新增或变更模板挂载，已有挂载保留；
- 新的 Reviewer run 一律按通用审查派发。

开关存放在共享控制面的 `settings` 表，按请求实时读取，因此在任意一台 Coordinator 上翻转后立即对所有实例生效，不需要重启，也不进入运行配置的 revision 历史。每次翻转记录一条审计，内容只有开或关。

开关只能由超级管理员修改。

## 模板资产

模板分两类：

- **内置模板**：编译进二进制，对所有租户可见、可挂载、可另存为租户副本，但正文对所有角色（含超级管理员）只读。当前内置一个 Go 语言审查样例，ID 为 `builtin:go-code-review`。
- **租户模板**：保存在各租户库，只有本租户可见。支持创建、编辑、复制、归档与恢复。

模板按版本保存。每次保存产生一个新的 revision，旧 revision 只增不改。归档（archived）表示停用：已归档模板不能被新挂载，已挂载的仓库在下一次派发时回退为通用审查；恢复后可再次被派发使用。

## 文件契约

一个模板就是一组文件，必须包含根目录的 `SKILL.md`；其余文件可以放在任意合法目录，例如 `references/`、`agents/`、`scripts/`，不再限定 `reference/`。导入时先在压缩包或文件夹的根目录、第一层目录中定位唯一的 `SKILL.md`，该文件所在目录就是模板根，根外的文件不导入。路径与内容在保存时校验：

| 约束 | 取值 |
| --- | --- |
| 文件数上限 | 64 |
| 单文件上限 | 1 MiB |
| 整包上限 | 4 MiB |
| 整包字符数上限 | 200 000 码点 |
| 路径段数上限 | 8 |
| 单段长度上限 | 128 字符 |
| 路径字符集 | 字母、数字、连字符、下划线、点、空格与 `/`，不含 `..` 与绝对路径 |

系统垃圾路径一律拒绝：任何以 `.` 开头的路径段（如 `.git/`、`.DS_Store`、`.env`）、`__MACOSX/`、`node_modules/`、`__pycache__/`、`Thumbs.db`、`ehthumbs.db`、`desktop.ini`、`$RECYCLE.BIN/`、`System Volume Information/`、以 `~` 结尾的备份名、`.pyc`/`.pyo` 编译产物。所有文件按 UTF-8 文本处理，二进制文件（图片、压缩包、可执行文件）不支持。

`SKILL.md` 缺失、路径非法、文件超限或引用不完整时保存请求被拒绝，错误信息说明具体是哪一项。正文统一规范化为 LF 换行，末尾保证一个换行符。

派发时这些文件会落到 Runner 工作区的 `runs/<runID>/review-skills/<slug>/` 目录下，`slug` 由服务端从模板名派生，不接受用户直接输入。这是 Coordinator 与 Runner 之间的文件契约：Runner 只接受一组 `review-skills/` 前缀的文件、要求存在 `SKILL.md`、并按该目录只读消费。

## 仓库挂载

模板通过仓库管理页挂到仓库上，一个仓库最多挂一个模板。挂载变更受开关约束，并要求模板处于已发布状态；模板归档后无法再挂到新仓库。

挂载变更与仓库的其他配置变更互不影响：平台探活、启用、停用、写回失败降级等操作不会改写模板挂载列。

## Reviewer run 的四种决定

每个新的 Reviewer run 在**首次投递之前**固定一次模板决定，此后只读。决定写在 run 行的 `review_template_*` 列上：

| 决定 | 含义 |
| --- | --- |
| `pending` | 尚未决定，run 刚创建 |
| `generic` | 使用内置审查指令，不带模板（开关关闭、仓库未挂载、或并发决定已被他人固定） |
| `applied` | 已应用某个模板的指定 revision |
| `fallback` | 尝试应用但未成功，回退为通用审查，并记录原因 |

`fallback` 的原因有三类：模板已归档、模板不存在、模板内容不可用。这三类是业务态回退，run 照常派发，只是在审查口径上退回通用指令。

系统级故障（读取开关失败、模板库不可达）**不会**退化为通用审查：这类故障在 run 创建之前就被拦下，本轮派发延后，下一个调度周期重试。因此控制面或模板库的短暂抖动不会消耗任务的重试额度，也不会让任务停在等待人工的状态。

派发过程中如果并发方已经固定了决定，本次派发直接采用对方的快照，不再覆盖。

历史 run（模板功能上线前创建）的该列为空，按通用审查处理，不会被追加快照。

## 派发时序与工作区

下面用一个真实形态的例子说明一次 Reviewer run 从派发到落盘的过程：仓库挂载了 `robustness-review` 模板，当前 revision 为 1，服务端派生的 slug 为 `robustness-review-81c774`。本图对应 `applied`；`generic` 和 `fallback` 不会生成 `review-skills/` 目录，`prompt.md` 里也没有指针块。

```mermaid
sequenceDiagram
    participant C as Coordinator
    participant R as Runner
    participant A as Agent（Claude Code / Codex CLI / pi）

    Note over C: Reviewer run 准备首次投递
    C->>C: 读取仓库挂载的模板与当前 revision
    C->>C: 校验文件，渲染指针块与 review-skills/ 任务包文件
    C->>C: 把指针块插进 prompt.md（执行现场之后、结果提交方式之前）
    C->>C: 固定本次决定，并留存本次投递的精确字节用于重放
    C->>R: 投递任务包（prompt.md、task-context.json、result-schema.json、review-skills/...）
    R->>R: 校验扩展文件路径，写入本次 run 的工作区
    R->>A: 启动 CLI；prompt.md 走 stdin；工作目录为 run 根
    A->>A: 读指针，打开 SKILL.md，按需读取清单中的引用文件
    A->>R: 按固定 schema 提交审查结果
    R->>C: 回传结果
```

模板只参与“怎么审”这一段：它不改变执行现场、结果提交方式和结果格式，也不能放宽人工介入底线。指针块本身只有目录与约束，不含 Markdown 正文，因此 Agent 必须真的去读工作区里的文件。

投递完成后，本次 run 的工作区大致是这样：

```
runs/run_20261205T090000Z_ab12cd34/
├─ prompt.md
├─ task-context.json
├─ result-schema.json
└─ review-skills/
   └─ robustness-review-81c774/
      ├─ SKILL.md
      └─ references/
         ├─ chain-tracing.md
         ├─ idempotency.md
         ├─ remediation.md
         ├─ resilience.md
         └─ retry.md
```

`prompt.md` 里的模板指针块是下面这样的节选：

```
审查方法模板：
- 名称：robustness-review
- 说明：robustness-review
- 版本：1
- 入口：review-skills/robustness-review-81c774/SKILL.md
- 文件清单：
  - review-skills/robustness-review-81c774/SKILL.md
  - review-skills/robustness-review-81c774/references/chain-tracing.md
  - review-skills/robustness-review-81c774/references/idempotency.md
  - review-skills/robustness-review-81c774/references/remediation.md
  - review-skills/robustness-review-81c774/references/resilience.md
  - review-skills/robustness-review-81c774/references/retry.md
先读入口，再按清单读取引用文件。模板规定检查次序、深度和判级，但不能改变本次执行现场、结果提交方式与结果格式。
...
```

指针中的路径相对于 run 根，也就是 Agent 的当前工作目录，因此 `review-skills/...` 可以直接打开。工作区里的这棵目录树是运行期副本，run 结束后随工作区清理删除；重放使用固定决定时留存的精确字节，而不是重新读取模板。

## 快照与保留

`applied` 与 `fallback` 会在固定决定时把本次投递的确切文件内容存成快照。快照的用途只有一个：run 重试或对账重放时按原字节重新投递，不重新读取模板。它不是模板的修订历史。

因此：

- 模板在 run 固定之后被编辑、归档或解除挂载，都不影响该 run 的后续重放；
- 快照缺失或损坏时重放会显式失败，而不是悄悄改用当前模板内容。

快照按 run 的终态回收：

- 成功且产物链完整的 run，在产物保留期到期、工作区清理时一并删除快照；
- 已确认停止的 run 走同一条清理链路；
- 失败、阻塞、中断的 run 不进入产物清理，其快照按同一保留期（7 天）单独回收，run 行与 `review_template_*` 决定列保留，可作为该 run 用过哪个模板的审计证据。

## 部署与升级顺序

模板文件契约是 Coordinator 与 Runner 之间的双向约定：Coordinator 会多投递 `review-skills/` 前缀的文件，Runner 需要认识这些文件。**未升级的 Runner 会拒绝包含模板文件的任务包。**

升级顺序因此固定为：

1. 先升级**所有** Runner，确认每个 Runner 都能接受新的任务包格式；
2. 再升级 Coordinator；
3. 最后在系统配置中打开审查模板开关。

文件布局规则的任何放宽都由两端共用的 `skillfile` 包实现，因此这类升级必须同时重建 Runner 与 Coordinator 镜像，并仍然遵循 Runner 先行的顺序；只升级 Coordinator 时，新布局的模板会被旧 Runner 拒绝。

如果在 Runner 未全部升级时打开开关，已挂载仓库的 Reviewer 派发会被旧 Runner 拒绝，任务在重试额度耗尽后停在等待人工。遇到这种情况：关闭开关、升级剩余 Runner，再重新打开。

滚动发布期间新旧 Coordinator 并存是安全的：开关读取与模板解析都在每次派发时现做，不依赖实例本地缓存；旧实例在收到新任务时会按其自身认知派发。

## 排障

Reviewer run 的详情可以回答"这个 run 用了哪个模板"：

- `review_template_mode` 是四种决定之一；
- `applied` 带模板 ID、名称、revision 与内容哈希；
- `fallback` 额外带一条原因说明。

如果 run 显示 `generic` 而管理员预期有模板，依次检查：全站开关是否打开、仓库是否仍在挂载、模板是否被归档。

如果任务停在等待人工且最后错误指向任务包投递，检查 Runner 版本是否落后于 Coordinator。
