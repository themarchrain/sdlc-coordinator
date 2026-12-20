# Runner Workspace Recovery and Quarantine

[中文版](runner-workspace-recovery.zh-CN.md)

This guide explains how Agent Runner restores run workspaces left on disk when it restarts, and how one bad workspace is isolated without taking down the whole execution plane. It is for deployment and operations staff.

## What happens at startup

When the Agent Runner container starts, the entrypoint runs the launcher's `--recover` as the runner user and scans every historical workspace under `<workspaceRoot>/runs/`.

- If the checks pass, the workspace ownership returns to runner (`10001:10001`). The workspace root gets mode `0700`; subdirectories gain owner `rwx` and regular files gain owner `rw`, while other permission bits stay unchanged.
- If the checks fail, the whole workspace moves to `<workspaceRoot>/quarantine/<runID>-<timestamp>`. Its files keep their original owners and modes; nothing is deleted or automatically chowned. Recovery continues with the other workspaces.

One bad workspace therefore affects only itself and does not stop the runner from starting.

## What counts as a failed check

- A file or directory owner outside `10001:10001`, `10002:10002`, or `10002:10001`.
- A device file or another special file that is not allowed in a workspace. Symlinks, named pipes, and sockets keep their modes and pass.
- A hard link inside the workspace that points outside it, or one hard-linked file shared by two runs.
- A non-directory entry directly under `runs/`, such as a symlink or a loose file.
- An unsafe workspace root, `runs/`, or existing `quarantine/`: wrong owner, mode, filesystem, or not a real directory.

The first three cases are isolated per run. The last two are container-level errors: startup fails and no workspace is moved.

## Quarantine permissions and retention

`quarantine/` must be on the same filesystem as `runs/`, owned by `runner:runner`, with mode `0700`. Agent processes (`10002`) cannot enter it.

Quarantined workspaces are not deleted automatically. The run is no longer at `runs/<runID>`, so later commit/push calls fail explicitly. If the run was still executing before the restart, Runner marks it interrupted; the coordinator record remains authoritative for task state.

## Logs

- Each time launcher quarantines a run, it writes one stderr line: `quarantined run workspace run_id=... source=... target=... reason=...`.
- Agent Runner checks `quarantine/` at startup. If it is non-empty, it writes a `quarantined run workspaces require review` warning with the path, entry count, and entry names.

## Operational inspection rules

- For a stopped workspace, inspect it with `docker exec -u runner`.
- For a running workspace, use `docker exec -u agent`, or copy it to a temporary directory and inspect the copy read-only.
- Never run Git commands that rewrite `.git/index` as root inside a workspace, such as `git status` or `git diff`.
- Before deployment, run a read-only scan of `workspaces/runs` and `quarantine/` for entries whose owner is outside `10001:10001`, `10002:10002`, or `10002:10001`; investigate the source before changing anything.

## Cleaning quarantine

Before cleanup, confirm the run is terminal in the coordinator and the cause has been reviewed. Normal retention is at most 7 days. Check immediately when host disk usage reaches 85% or `quarantine/` exceeds 1 GB.

Quarantine may contain `0700` subtrees owned by root or agent, which the unprivileged runner user cannot remove. Cleanup must be done by container root or a host administrator, deleting one exact entry name at a time:

```sh
rm -rf /app/workspaces/quarantine/<exact-entry-name>
```

Do not delete the `quarantine/` root itself, and do not use wildcard batch deletion.
