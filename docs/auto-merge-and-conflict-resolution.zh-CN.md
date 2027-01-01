# 自动合并与冲突解决

[English version](auto-merge-and-conflict-resolution.en.md)

本文说明 Coordinator 的自动合并入口、受控合并交付、自动与人工触发解冲突，以及相关产品边界。

## 自动合并入口的职责

`RunAutoMergeGate` 扫描已经完成、尚未产生 `merge_gate_audits` 记录的 `verify_merge_request` 验证任务。它只在组织开启自动合并时运行，职责是核对证据并调用平台合并接口，不负责调度任务，也不运行 Agent。

自动合并依据全部满足后才放行：

- `TesterWorker` 的 `verification_verdict` 为 `verification_passed`，且 `verification_head_sha` 等于验证任务上下文中的 `merge_request.head_sha`。
- 上游 `ReviewerWorker` 的 `review_verdict` 为 `approved`，且审查上下文记录的头部与验证头部一致。
- 验证任务绑定的注册仓库仍为启用状态。
- 平台实时 PR 头部仍等于证据头部 `head_sha`，合并请求在调用前重新读取仓库状态。
- 合并调用携带预期头部；平台拒绝或结果不确定时先回读实时状态，确认已合并则按 `merged` 记审计，确认未发出才允许回落或重试。

`merge_gate_audits` 每验证任务至多一行，记录 `merged`、`fallback` 或 `conflict_resolution_dispatched` 及逐项原因。合并调用前先持久化 `action_admissions` 准入记录；合并调用、`fallback` 满足人工触达条件时的 IM 通知记录持久化，以及冲突场景的 `StartOrResumeMergeRequestRework` 派发均先于终态 `merge_gate_audits` 审计写入，瞬时失败时保留无审计状态供下一轮继续评估重试。

## 受控合并交付

`sync_target_branch` 模式复用 `rework_merge_request` 任务：

- Coordinator 在工作区准备阶段拉取目标分支 `M2` 与源分支 `C1`，执行 `git merge --no-commit --no-ff`。
- `M2` 已在 `C1` 历史中时为 `up_to_date`：不创建提交、不推送、不启动 Agent，直接推进任务到 `waiting_merge`。
- 无冲突时为 `clean`：Coordinator 通过既有交付准入、检查点和推送链路创建双父合并提交并推送，不启动 Agent。
- 有冲突时为 `conflicted`：保留工作区和冲突标记，启动 `DeveloperWorker` 解决列出的冲突文件，再经同一交付链路提交和推送。

交付检查点钉住基线 `BaselineSHA`、合并目标 `MergeTargetSHA` 和冲突文件清单 `ConflictFiles`。提交校验要求：

- 提交的直接父提交依次为 `[BaselineSHA, MergeTargetSHA]`。
- 索引中没有未解决冲突项，受信冲突文件中没有残留冲突块或冲突起止标记（行首 `<<<<<<< `、冲突块内整行 `=======`、行首 `>>>>>>> ` 及未闭合的冲突块）；冲突块外独立存在的 `=======` 或 `=========` 分隔线允许通过。
- `.git/MERGE_HEAD` 与受信合并目标一致，提交消息、作者和提交者身份通过校验，并追加可信运行尾注。
- 推送固定提交 SHA，远端漂移时拒绝强推；远端已是同一提交时幂等成功；推送后收尾失败的场景下，重新准备若发现远端头正是 `[ExpectedHeadSHA, TargetSHA]` 的双父合并提交，则按已最新收尾。

Schema 版本 17 增加交付检查点的合并元数据。Coordinator 与 Runner 需要成对升级，因为旧的 Runner 不识别 `sync_target_branch` 相关字段。

## 自动触发冲突解决

平台错误分类：

- GitHub：`PUT pulls/{n}/merge` 返回 405，消息为 `Pull Request is not mergeable` 或包含 `merge conflict`，并且回读实时 PR 的 `mergeable_state` 为 `dirty` 时，才映射为 `ErrMergeConflict`；保护规则未满足、草稿、`unknown` 和读取失败保持平台拒绝。
- Gitea：409 的结构化 `MergeError` 响应体需要带有冲突输出证据才映射为 `ErrMergeConflict`；无共同历史、空输出等结构化错误映射为平台拒绝；`head out of date` 保持头部失配；405 `Please try again later` 保持可重试。
- GitLab：`PUT .../merge` 携带 `sha` 头部断言且不删除源分支，不启用 `merge_when_pipeline_succeeds`；`409` 映射为头部失配；`405`、`406`、`422` 且错误体未截断时，通过 `GET .../merge_requests/:iid?with_merge_status_recheck=true` 实时确认 MR 处于 `opened` 状态且 `has_conflicts` 为真或 `detailed_merge_status` 为 `conflict`，才映射为 `ErrMergeConflict`；`need_rebase`、管道失败、审批未满足、草稿、`checking`、`unchecked` 及回读失败均保持平台拒绝。

`RunAutoMergeGate` 捕获 `ErrMergeConflict` 后执行：

1. 回读 PR 实时状态，已合并则记 `merged`，头部变化或状态不是 `open` 则回落人工。
2. 确认本次合并动作未发出，避免向平台重复提交合并请求。
3. 按仓库与 PR 统计 `conflict_resolution_dispatched` 审计次数，达到 2 次则回落人工并写明达到自动尝试上限。
4. 调用 `StartOrResumeMergeRequestRework`，携带 `SyncTargetBranch: true` 和内部可信 `TriggerSource: "merge_gate"`，跳过评论备注与评论者鉴权，不向 PR 写评论。
5. 成功新建或拉起任务时写 `conflict_resolution_dispatched` 审计；同一 PR 已有在途返工任务时本次评估延后，不写终态审计，后续继续评估；任务已终态或请求无效时回落人工。

人工斜杠命令不受 2 次自动尝试上限限制。

## 人工斜杠命令

`/ignore`：

- Issue 评论和 PR 评论均生效，只检查正文第一条非空行的首个词，大小写不敏感。
- 必须完整匹配 `/ignore`，正文其他位置出现该词不影响正常处理。

4 个解冲突别名等价：`/fix-conflict`、`/fix-conflicts`、`/resolve-conflict`、`/resolve-conflicts`。

- 仅识别第一条非空行首个词，大小写不敏感，必须是完整词；命令后的同行文本和后续行组成补充上下文，空上下文使用默认说明。
- 只在 PR 评论上生效，Issue 评论不识别为解冲突命令；原有 `Developer Agent: resume` 评论保持兼容。
- 所有别名都转换为同一种 `MergeRequestReworkRequest`，沿同一 PR 去重键 `<source>:mr-rework:<project_id>:<iid>`、同一原子恢复逻辑和同一受控合并交付链路执行；webhook 元数据不能伪造内部 `merge_gate` 触发来源。

## 产品形态与权衡

- 仅在组织开启自动合并且仓库未关闭 `tester` 验证时，自动合并门禁才会在验证完成后尝试合并并在冲突时自动派发解冲突；其余场景通过 PR 斜杠命令手动触发，避免在不需要自动合并时持续产生合并提交和额外审查、测试触发。
- 不监听目标分支推送事件，因此未开启自动合并的仓库在目标分支前进后可能产生冲突，需要人工用斜杠命令处理；这个窗口换取更少的主动触发和行为复杂度。
- 推送合并提交后仍由平台同步事件触发正常代码审查与测试，合并提交带入的目标分支改动会进入 `C1..C2` 的增量差异范围，这是已知边界。
- 纯无冲突合并提交跳过审查、多提交交付和仓库级工作区保留时长均未纳入当前实现。
