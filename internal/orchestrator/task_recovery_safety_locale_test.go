package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/adapters/codehost"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/store/repository"
)

func TestRecoverySafetyReaderLocalizesOwnedReasons(t *testing.T) {
	db := openRecoverySafetyDB(t)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	repositoryID := "repo-owned-reasons"
	reader := &RecoverySafetyReader{
		Store:            repository.NewTaskRecoveryRepository(db),
		RepositoryLookup: fakeRecoveryRepositoryLookup{repo: &registeredrepo.RegisteredRepository{RepositoryID: repositoryID, Status: registeredrepo.StatusEnabled}},
		ObjectReader:     fakeRecoveryObjectReader{object: RecoveryObjectState{HeadSHA: "head-1", State: codehost.MergeRequestStateOpen}},
		Now:              func() time.Time { return now },
	}
	cases := []struct {
		name  string
		task  *model.Task
		field func(RecoveryFacts) string
		zh    string
		en    string
	}{
		{
			name: "invalid context",
			task: &model.Task{
				TaskID: "task-owned-context", DedupeKey: "dedupe-owned-context", Type: "review_mr", Role: "ReviewerWorker",
				RepositoryID: &repositoryID, Status: model.TaskStatusBlocked, ContextJSON: `{invalid`,
			},
			field: func(facts RecoveryFacts) string { return facts.ContextReason },
			zh:    "任务上下文不是合法 JSON",
			en:    "The task context is not valid JSON.",
		},
		{
			name: "missing merge request",
			task: &model.Task{
				TaskID: "task-owned-merge-request", DedupeKey: "dedupe-owned-merge-request", Type: "review_mr", Role: "ReviewerWorker",
				RepositoryID: &repositoryID, Status: model.TaskStatusBlocked, ContextJSON: `{}`,
			},
			field: func(facts RecoveryFacts) string { return facts.TaskObjectReason },
			zh:    "任务上下文缺少 merge_request",
			en:    "The task context is missing merge_request.",
		},
		{
			name: "invalid object identity",
			task: &model.Task{
				TaskID: "task-owned-identity", DedupeKey: "dedupe-owned-identity", Type: "review_mr", Role: "ReviewerWorker",
				RepositoryID: &repositoryID, Status: model.TaskStatusBlocked,
				ContextJSON: `{"merge_request":{"iid":0,"head_sha":""}}`,
			},
			field: func(facts RecoveryFacts) string { return facts.TaskObjectReason },
			zh:    "任务上下文的 PR/MR iid 或 head_sha 无效",
			en:    "The PR/MR iid or head_sha in the task context is invalid.",
		},
		{
			name: "missing target repository",
			task: &model.Task{
				TaskID: "task-owned-target-repo", DedupeKey: "dedupe-owned-target-repo", Type: "bugfix", Role: "DeveloperWorker",
				RepositoryID: &repositoryID, Status: model.TaskStatusBlocked, ContextJSON: `{}`,
			},
			field: func(facts RecoveryFacts) string { return facts.TaskObjectReason },
			zh:    "任务缺少目标仓库",
			en:    "The task is missing a target repository.",
		},
		{
			name: "unbound repository",
			task: &model.Task{
				TaskID: "task-owned-unbound", DedupeKey: "dedupe-owned-unbound", Type: "bugfix", Role: "DeveloperWorker",
				TargetRepo: "group/project", Status: model.TaskStatusBlocked, ContextJSON: `{}`,
			},
			field: func(facts RecoveryFacts) string { return facts.RepositoryLookupError },
			zh:    "任务未绑定注册仓库",
			en:    "The task is not bound to a registered repository.",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := db.Create(testCase.task).Error; err != nil {
				t.Fatal(err)
			}
			defaultFacts, err := reader.Read(context.Background(), testCase.task.TaskID)
			if err != nil {
				t.Fatalf("read default facts: %v", err)
			}
			englishFacts, err := reader.Read(i18n.WithLocale(context.Background(), i18n.EN), testCase.task.TaskID)
			if err != nil {
				t.Fatalf("read english facts: %v", err)
			}
			if got := testCase.field(defaultFacts); got != testCase.zh {
				t.Fatalf("default reason = %q, want %q", got, testCase.zh)
			}
			if got := testCase.field(englishFacts); got != testCase.en {
				t.Fatalf("english reason = %q, want %q", got, testCase.en)
			}
			if defaultFacts.SnapshotVersion != englishFacts.SnapshotVersion {
				t.Fatalf("localization changed the snapshot identity: %q / %q", defaultFacts.SnapshotVersion, englishFacts.SnapshotVersion)
			}
		})
	}

	t.Run("missing repository lookup", func(t *testing.T) {
		task := &model.Task{
			TaskID: "task-owned-lookup-missing", DedupeKey: "dedupe-owned-lookup-missing", Type: "bugfix", Role: "DeveloperWorker",
			RepositoryID: &repositoryID, TargetRepo: "group/project", Status: model.TaskStatusBlocked, ContextJSON: `{}`,
		}
		if err := db.Create(task).Error; err != nil {
			t.Fatal(err)
		}
		missingLookup := &RecoverySafetyReader{Store: reader.Store, ObjectReader: reader.ObjectReader, Now: reader.Now}
		defaultFacts, err := missingLookup.Read(context.Background(), task.TaskID)
		if err != nil {
			t.Fatalf("read default facts: %v", err)
		}
		if defaultFacts.RepositoryLookupError != "repository lookup is unavailable" {
			t.Fatalf("default finder diagnostic changed: %q", defaultFacts.RepositoryLookupError)
		}
		englishFacts, err := missingLookup.Read(i18n.WithLocale(context.Background(), i18n.EN), task.TaskID)
		if err != nil {
			t.Fatalf("read english facts: %v", err)
		}
		if englishFacts.RepositoryLookupError != "Repository lookup is unavailable." {
			t.Fatalf("english finder diagnostic = %q", englishFacts.RepositoryLookupError)
		}
	})

	t.Run("unknown object state", func(t *testing.T) {
		task := &model.Task{
			TaskID: "task-owned-object-state", DedupeKey: "dedupe-owned-object-state", Type: "review_mr", Role: "ReviewerWorker",
			RepositoryID: &repositoryID, Status: model.TaskStatusBlocked,
			ContextJSON: `{"merge_request":{"iid":21,"head_sha":"head-1"}}`,
		}
		if err := db.Create(task).Error; err != nil {
			t.Fatal(err)
		}
		unknownState := &RecoverySafetyReader{
			Store: reader.Store, RepositoryLookup: reader.RepositoryLookup,
			ObjectReader: fakeRecoveryObjectReader{object: RecoveryObjectState{HeadSHA: "head-1"}},
			Now:          reader.Now,
		}
		defaultFacts, err := unknownState.Read(context.Background(), task.TaskID)
		if err != nil {
			t.Fatalf("read default facts: %v", err)
		}
		if defaultFacts.ObjectStateError != "任务目标状态缺失或无法识别" {
			t.Fatalf("default object state reason = %q", defaultFacts.ObjectStateError)
		}
		englishFacts, err := unknownState.Read(i18n.WithLocale(context.Background(), i18n.EN), task.TaskID)
		if err != nil {
			t.Fatalf("read english facts: %v", err)
		}
		if englishFacts.ObjectStateError != "The task object state is missing or unrecognized." {
			t.Fatalf("english object state reason = %q", englishFacts.ObjectStateError)
		}
	})

	t.Run("missing task object", func(t *testing.T) {
		objectValid, objectReason, contextValid, contextReason, _ := validateRecoveryTaskObject(nil, i18n.ZhCN)
		if objectValid || contextValid || objectReason != "任务不存在" || contextReason != "任务上下文不存在" {
			t.Fatalf("default nil task reasons = %q / %q", objectReason, contextReason)
		}
		_, englishObjectReason, _, englishContextReason, _ := validateRecoveryTaskObject(nil, i18n.EN)
		if englishObjectReason != "The task does not exist." || englishContextReason != "The task context does not exist." {
			t.Fatalf("english nil task reasons = %q / %q", englishObjectReason, englishContextReason)
		}
	})

	t.Run("upstream diagnostics are preserved", func(t *testing.T) {
		upstreamDB := openRecoverySafetyDB(t)
		upstreamRepositoryID := "repo-upstream-diagnostic"
		task := &model.Task{
			TaskID: "task-owned-upstream", DedupeKey: "dedupe-owned-upstream", Type: "review_mr", Role: "ReviewerWorker",
			RepositoryID: &upstreamRepositoryID, Status: model.TaskStatusBlocked,
			ContextJSON: `{"merge_request":{"iid":21,"head_sha":"head-1"}}`,
		}
		if err := upstreamDB.Create(task).Error; err != nil {
			t.Fatal(err)
		}
		upstreamReader := &RecoverySafetyReader{
			Store:            repository.NewTaskRecoveryRepository(upstreamDB),
			RepositoryLookup: fakeRecoveryRepositoryLookup{err: errors.New("repository lookup synthetic failure")},
			ObjectReader:     fakeRecoveryObjectReader{err: errors.New("object read synthetic failure")},
			Now:              func() time.Time { return now },
		}
		for _, ctx := range []context.Context{context.Background(), i18n.WithLocale(context.Background(), i18n.EN)} {
			facts, err := upstreamReader.Read(ctx, task.TaskID)
			if err != nil {
				t.Fatalf("read facts: %v", err)
			}
			if facts.RepositoryLookupError != "repository lookup synthetic failure" {
				t.Fatalf("repository diagnostic was rewritten: %q", facts.RepositoryLookupError)
			}
			if facts.ObjectStateError != "object read synthetic failure" || facts.HeadCheckError != "object read synthetic failure" {
				t.Fatalf("object diagnostic was rewritten: %q / %q", facts.ObjectStateError, facts.HeadCheckError)
			}
		}
	})
}
