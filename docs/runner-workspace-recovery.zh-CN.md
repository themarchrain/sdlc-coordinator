# Runner 工作区启动恢复与隔离

[English version](runner-workspace-recovery.en.md)

本文说明 Agent Runner 重启时如何恢复留在磁盘上的 run 工作区，以及单个异常工作区如何被隔离，避免影响整个执行面。它面向部署和运维人员。

## 启动时发生什么

Agent Runner 容器启动时，入口脚本先以 runner 身份执行 launcher 的 `--recover`，扫描 `<workspaceRoot>/runs/` 下的每个历史工作区。

- 检查通过：工作区属主恢复为 runner（`10001:10001`），工作区根目录权限设为 `0700`；子目录补齐属主 `rwx`，普通文件补齐属主 `rw`，其余权限位保持不变。
- 检查失败：该工作区整体移入 `<workspaceRoot>/quarantine/<runID>-<timestamp>`。内部文件保持原属主和权限，不删除，也不自动改属主；恢复流程继续处理其他工作区。

因此，一个坏工作区只影响它自己，不会阻止 runner 启动。

## 什么情况会检查失败

- 文件或目录属主不在 `10001:10001`、`10002:10002`、`10002:10001` 之内。
- 工作区含设备文件等不允许的特殊文件；符号链接、命名管道和套接字保留原模式放行。
- 工作区内的硬链接指向工作区外，或两个 run 共享同一个硬链接文件。
- `runs/` 下出现非目录条目，例如符号链接或散落文件。
- 工作区根目录、`runs/` 或已存在的 `quarantine/` 本身不安全，包括属主、权限、文件系统或真实目录检查失败。

前三类按 run 隔离；后两类属于容器级错误，启动直接失败，不移动任何工作区。

## 隔离目录的权限与保留

`quarantine/` 必须与 `runs/` 在同一文件系统，属主为 `runner:runner`，权限为 `0700`。Agent 进程（`10002`）无法进入隔离目录。

隔离目录不会自动删除。被隔离的 run 不再位于 `runs/<runID>`，后续 commit/push 会显式失败；如果该 run 在重启前仍在执行，Runner 会把它标记为 interrupted，具体任务状态以协调器记录为准。

## 日志

- launcher 每隔离一个 run，向 stderr 输出一行：`quarantined run workspace run_id=... source=... target=... reason=...`。
- Agent Runner 启动时检查 `quarantine/`。只要目录非空，就写一条 `quarantined run workspaces require review` 警告日志，包含路径、条目数和条目名称。

## 运维排查规范

- 已停止的工作区：用 `docker exec -u runner` 查看。
- 运行中的工作区：用 `docker exec -u agent`，或复制到临时目录后只读查看。
- 禁止以 root 身份在工作区运行会改写 `.git/index` 的 Git 命令，例如 `git status`、`git diff`。
- 部署前只读扫描 `workspaces/runs` 和 `quarantine/`，确认没有属主组合在 `10001:10001`、`10002:10002`、`10002:10001` 之外的条目；发现异常先核查来源。

## 隔离目录清理

清理前确认对应 run 在协调器已终态，并完成原因核查。常规留存不超过 7 天；宿主机磁盘使用率达到 85%，或 `quarantine/` 总占用超过 1 GB 时，立即核查并清理。

隔离目录内可能有 root 或 agent 属主的 `0700` 子树，普通 runner 用户删不掉。清理必须由容器内 root 或宿主机管理员执行，并且只按完整条目名精确删除：

```sh
rm -rf /app/workspaces/quarantine/<exact-entry-name>
```

不要删除 `quarantine/` 根目录本身，也不要用通配符批量删除。
