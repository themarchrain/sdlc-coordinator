# Review Templates (After Deployment)

[中文版](review-templates.zh-CN.md)

This guide explains how the review template feature behaves, its default state, the file contract, and the upgrade order. It is for super administrators and tenant administrators of an already deployed Coordinator. It is not a full deployment guide and does not cover AI provider or Runner installation.

## What this feature does

Reviewer runs use the built-in review instructions by default. A review template lets an administrator attach a versioned review method (one `SKILL.md` plus optional reference files) to a repository, so that reviewer runs for that repository read this method at dispatch time.

A template changes only how the reviewer reviews. It does not change result submission: the result schema, the MCP submission path, and the writeback chain stay the same.

## Default state and the switch

Review templates are controlled by one global switch and are **off by default**. While the switch is off:

- template administration returns unavailable to tenant administrators and the UI hides the entry;
- repositories cannot add or change template mounts, existing mounts are kept;
- every new reviewer run is dispatched as a generic review.

The switch lives in the shared control-plane `settings` table and is read per request, so flipping it on any Coordinator instance takes effect on every instance immediately. It needs no restart and does not enter the runtime configuration revision history. Each flip writes one audit entry whose content is only on or off.

Only a super administrator can change the switch.

## Template assets

There are two kinds of templates:

- **Built-in templates** ship inside the binary. Every tenant can see, mount, and copy them, but the body is read-only for every role, including super administrators. One built-in Go review sample exists today with the ID `builtin:go-code-review`.
- **Tenant templates** live in each tenant database and are visible only to that tenant. They support create, edit, copy, archive, and restore.

Templates are versioned. Every save produces a new revision and old revisions are append-only. Archiving means retired: an archived template cannot be mounted on new repositories, already mounted repositories fall back to a generic review at the next dispatch, and restoring makes it dispatchable again.

## File contract

A template is a set of files that must contain a root `SKILL.md`; every other file may live under any valid directory, for example `references/`, `agents/`, or `scripts/`, and is no longer limited to `reference/`. On import the template root is the single directory — the archive or folder root, or one wrapper folder below it — that holds `SKILL.md`; files outside it are not imported. Paths and content are validated on save:

| Constraint | Value |
| --- | --- |
| Files per bundle | 64 |
| Bytes per file | 1 MiB |
| Bytes per bundle | 4 MiB |
| Code points per bundle | 200,000 |
| Path segments | 8 |
| Length per segment | 128 characters |
| Path characters | letters, digits, hyphen, underscore, dot, space and `/`; no `..` and no absolute paths |

System junk paths are rejected: any path segment starting with `.` (such as `.git/`, `.DS_Store`, `.env`), `__MACOSX/`, `node_modules/`, `__pycache__/`, `Thumbs.db`, `ehthumbs.db`, `desktop.ini`, `$RECYCLE.BIN/`, `System Volume Information/`, names ending with `~`, and `.pyc`/`.pyo` artifacts. Every file is treated as UTF-8 text; binary files (images, archives, executables) are not supported.

A save request is rejected when `SKILL.md` is missing, a path is invalid, a limit is exceeded, or a reference is incomplete, and the error names the specific violation. Content is normalized to LF line endings with exactly one trailing newline.

At dispatch time these files land in the Runner workspace under `runs/<runID>/review-skills/<slug>/`. The slug is derived server-side from the template name and is never taken from user input. This is the file contract between Coordinator and Runner: the Runner accepts only a set of files prefixed with `review-skills/`, requires `SKILL.md` to exist, and consumes the directory read-only.

## Repository mounts

A template is mounted from the repository page, at most one template per repository. Mount changes are gated by the switch and require the template to be published; an archived template cannot be mounted on a new repository.

Mount changes are independent from other repository settings: platform probes, enable, disable, and writeback demotion never rewrite the mount column.

## The four reviewer run decisions

Every new reviewer run fixes its template decision once **before the first delivery** and is read-only afterwards. The decision is written on the run row's `review_template_*` columns:

| Decision | Meaning |
| --- | --- |
| `pending` | Not decided yet, the run was just created |
| `generic` | Use the built-in instructions without a template (switch off, no mount, or a concurrent decision already won) |
| `applied` | A specific revision of a template was applied |
| `fallback` | Applying a template failed and the run fell back to a generic review, with a recorded reason |

There are three fallback reasons: the template was archived, the template does not exist, or the template content is unusable. These are business-state rollbacks: the run is still dispatched and only the review method falls back.

System failures (reading the switch, reaching the template store) **never** degrade into a generic review. They are intercepted before the run is created, the dispatch is deferred, and the next scheduling cycle retries. A short control-plane or template-store outage therefore consumes no retry budget and never parks a task waiting for a human.

If a concurrent dispatcher has already fixed the decision, this dispatch adopts that snapshot instead of overwriting it.

Legacy runs created before this feature keep the column empty and are treated as generic reviews without gaining a snapshot.

## Snapshots and retention

`applied` and `fallback` store the exact delivered files as a snapshot when the decision is fixed. A snapshot has one purpose: replaying the run with the original bytes on retry or reconciliation, without re-reading the template. It is not template revision history.

Therefore:

- editing, archiving, or unmounting a template after a run fixed its decision does not affect that run's replay;
- a missing or corrupt snapshot fails the replay explicitly instead of silently using the current template content.

Snapshots are reclaimed by run terminal state:

- a succeeded run with a complete artifact chain loses its snapshot when the artifact retention window expires and the workspace is cleaned;
- a confirmed stopped run goes through the same cleanup path;
- failed, blocked, and interrupted runs never enter artifact cleanup, so their snapshots are reclaimed separately on the same retention window (7 days). The run row and its `review_template_*` decision columns are kept as audit evidence of which template the run used.

## Deployment and upgrade order

The file contract is a two-way agreement between Coordinator and Runner: Coordinator delivers additional files prefixed with `review-skills/`, and the Runner has to recognize them. **A Runner that has not been upgraded rejects task bundles that carry template files.**

The upgrade order is therefore fixed:

1. Upgrade **every** Runner first and confirm each one accepts the new task bundle format;
2. then upgrade Coordinator;
3. finally turn the review template switch on in the system configuration.

Any relaxation of the file layout lives in the shared `skillfile` package, so such an upgrade must rebuild both the Runner and Coordinator images and still follows the Runner-first order; upgrading only the Coordinator makes old Runners reject templates that use the new layout.

Turning the switch on while some Runners are still old makes old Runners reject reviewer dispatches for mounted repositories, and tasks park waiting for a human once the retry budget is exhausted. To recover: turn the switch off, upgrade the remaining Runners, then turn it back on.

Mixed Coordinator versions during a rolling release are safe: the switch read and the template resolution both happen per dispatch and depend on no local cache, while an old instance dispatches new tasks according to its own view.

## Troubleshooting

A reviewer run's detail answers "which template did this run use":

- `review_template_mode` is one of the four decisions;
- `applied` carries the template ID, name, revision, and content hash;
- `fallback` adds a reason.

If a run shows `generic` while an administrator expected a template, check in order: whether the global switch is on, whether the repository is still mounted, and whether the template was archived.

If a task parks waiting for a human and the last error points at task bundle delivery, check whether the Runner version lags behind Coordinator.
