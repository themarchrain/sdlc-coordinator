# Auto Merge and Conflict Resolution

[Chinese version](auto-merge-and-conflict-resolution.zh-CN.md)

This document describes the Coordinator's auto-merge entry point, controlled merge delivery, automatic and manual conflict resolution triggers, and the related product boundaries.

## Role of the Auto-Merge Entry Point

`RunAutoMergeGate` scans completed `verify_merge_request` verification tasks that do not yet have a `merge_gate_audits` row. It runs only when auto merge is enabled for the organization. Its job is to verify evidence and call the platform merge API; it neither schedules tasks nor runs an Agent.

The gate merges only when all of the following hold:

- `TesterWorker` recorded `verification_verdict = verification_passed`, and `verification_head_sha` equals `merge_request.head_sha` in the verification task context.
- The parent `ReviewerWorker` recorded `review_verdict = approved` at the same head.
- The registered repository bound to the verification task is still enabled.
- The live pull request head on the platform still equals the evidence head `head_sha`; the repository state is re-read before the merge call.
- The merge call asserts the expected head. On platform rejection or an uncertain result, the gate reads live state again: confirmed merged is audited as `merged`, and only a confirmed unsent action may fall back or retry.

`merge_gate_audits` stores at most one row per verification task, with decision `merged`, `fallback`, or `conflict_resolution_dispatched` and detailed reasons. An `action_admissions` admission record is persisted before the merge call; the merge call itself, persistence of the IM effect for a `fallback` that qualifies for human notification, and dispatch of `StartOrResumeMergeRequestRework` for a conflict all happen before the terminal `merge_gate_audits` write, so a transient failure leaves no audit row and the next evaluation retries.

## Controlled Merge Delivery

The `sync_target_branch` mode reuses `rework_merge_request` tasks:

- During workspace preparation, the Coordinator fetches the target branch `M2` and source branch `C1` and runs `git merge --no-commit --no-ff`.
- `up_to_date` when `M2` is already in `C1` history: no commit, push, or Agent is started; the task moves to `waiting_merge`.
- `clean` when the merge has no conflicts: the Coordinator creates and pushes a two-parent merge commit through the existing delivery admission, checkpoint, and push chain without starting an Agent.
- `conflicted` when conflicts exist: the workspace keeps conflict markers, `DeveloperWorker` resolves the listed conflict files, and the same delivery chain commits and pushes the result.

The delivery checkpoint pins `BaselineSHA`, `MergeTargetSHA`, and the trusted `ConflictFiles` list. Delivery validation requires:

- Commit parents are exactly `[BaselineSHA, MergeTargetSHA]`.
- No unmerged index entries remain, and trusted conflict files contain no residual conflict blocks or conflict boundary markers (a line starting with `<<<<<<< `, an exact `=======` line inside a conflict block, a line starting with `>>>>>>> `, or an unclosed conflict block); standalone `=======` or `=========` separator lines outside a conflict block are allowed.
- `.git/MERGE_HEAD` matches the trusted merge target, commit message, author, and committer identity are verified, and the trusted run trailer is appended.
- Push sends the fixed commit SHA and rejects remote drift instead of force pushing. Pushing the same SHA again is idempotent. If completion fails after a successful push, a new preparation recognizes a remote head that is exactly the `[ExpectedHeadSHA, TargetSHA]` two-parent merge commit and completes as already up to date.

Schema version 17 adds the delivery checkpoint merge metadata. Coordinator and Runner must be upgraded together because older Runners do not understand `sync_target_branch` fields.

## Automatic Conflict Resolution Trigger

Platform error classification:

- GitHub: a 405 from `PUT pulls/{n}/merge` with message `Pull Request is not mergeable` or containing `merge conflict` maps to `ErrMergeConflict` only when a live pull request read reports `mergeable_state = dirty`. Branch protection, draft state, `unknown`, and read failures stay platform rejections.
- Gitea: a 409 structured `MergeError` body maps to `ErrMergeConflict` only when it carries conflict output evidence. Unrelated histories and empty structured outputs map to platform rejection; `head out of date` stays a head mismatch; 405 `Please try again later` stays retryable.
- GitLab: `PUT .../merge` carries the `sha` head assertion, leaves the source branch in place, and does not enable `merge_when_pipeline_succeeds`. A `409` maps to a head mismatch. For `405`, `406`, or `422` with an untruncated error body, the client re-reads `GET .../merge_requests/:iid?with_merge_status_recheck=true` and maps to `ErrMergeConflict` only when the MR is `opened` with `has_conflicts` true or `detailed_merge_status` equal to `conflict`; `need_rebase`, pipeline failures, unsatisfied approvals, draft state, `checking`, `unchecked`, and read-back failures remain platform rejections.

On `ErrMergeConflict`, the gate:

1. Re-reads live pull request state. If merged, records `merged`; if the head changed or state is not `open`, falls back to human handling.
2. Confirms the merge action was not sent, preventing duplicate merge calls.
3. Counts `conflict_resolution_dispatched` audits for the repository and pull request. At two attempts, it falls back with the limit reason.
4. Calls `StartOrResumeMergeRequestRework` with `SyncTargetBranch: true` and trusted internal `TriggerSource: "merge_gate"`, skipping comment note and commenter authorization checks without writing a pull request comment.
5. Writes a `conflict_resolution_dispatched` audit when a task is created or resumed. If the same pull request already has an active rework task, the evaluation defers without a terminal audit and is retried later. Terminal or invalid task states fall back to human handling.

Manual slash commands are not limited by the two automatic attempts.

## Manual Slash Commands

`/ignore`:

- Works on both issue and pull request comments and checks only the first word of the first non-empty line, case-insensitively.
- It must match `/ignore` as a complete word; mentioning it elsewhere in the body does not suppress normal processing.

Four equivalent conflict resolution aliases: `/fix-conflict`, `/fix-conflicts`, `/resolve-conflict`, `/resolve-conflicts`.

- Only the first word of the first non-empty line is recognized, case-insensitively and as a complete word. Remaining text on that line and following lines form the resume context; an empty context uses the default instruction.
- They apply only to pull request comments, and the existing `Developer Agent: resume` comment remains supported.
- All aliases produce the same `MergeRequestReworkRequest` and use the same pull-request dedupe key `<source>:mr-rework:<project_id>:<iid>`, atomic resume path, and controlled merge delivery chain. Webhook metadata cannot spoof the internal `merge_gate` trigger source.

## Product Shape and Trade-offs

- Only when auto merge is enabled for the organization and `tester` verification is not disabled for the repository does the auto-merge gate attempt a merge after verification completes and automatically dispatch conflict resolution on conflict; all other cases are triggered manually through a pull request slash command, avoiding repeated merge commits and extra review/test triggers when automatic merging is not intended.
- Target branch pushes are not monitored. Repositories without auto merge can therefore accumulate conflicts after the target moves and require a manual slash command. This window keeps proactive triggers and behavioral complexity low.
- After a merge commit is pushed, normal code review and tests still run from the platform synchronize event. Changes brought in from the target branch are included in the `C1..C2` incremental diff, which is a known boundary.
- Skipping review for clean merge-only commits, multi-commit delivery, and repository-level workspace retention duration are not part of the current implementation.
