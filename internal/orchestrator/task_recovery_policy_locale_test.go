package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sdlc-coordinator/internal/failure"
	"sdlc-coordinator/internal/i18n"
	"sdlc-coordinator/internal/model"
)

func TestRecoveryLocaleDoesNotUseBlockerCodeAsKey(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(*RecoveryFacts)
		wantCode string
		wantZH   string
		wantEN   string
	}{
		{
			name:     "missing trusted evidence",
			mutate:   func(facts *RecoveryFacts) { facts.Runs = nil; facts.Executions = nil },
			wantCode: RecoverySafetyExecutionUnconfirmed,
			wantZH:   "缺少前次执行已结束或未开始的受信证据",
			wantEN:   "No trusted evidence shows that the previous execution finished or never started.",
		},
		{
			name:     "missing end record",
			mutate:   func(facts *RecoveryFacts) { facts.Executions = nil },
			wantCode: RecoverySafetyExecutionUnconfirmed,
			wantZH:   "缺少前次执行的结束记录，Runner 404 或投影缺失不能证明执行已退出",
			wantEN:   "The previous execution has no completion record; a Runner 404 or a missing projection does not prove that the execution exited.",
		},
		{
			name: "identity mismatch",
			mutate: func(facts *RecoveryFacts) {
				facts.Executions[0].Status = model.AgentExecutionStatusSucceeded
				facts.Executions[0].ExecutionID = "other-execution"
			},
			wantCode: RecoverySafetyExecutionUnconfirmed,
			wantZH:   "执行身份与旧 Run 不一致",
			wantEN:   "The execution identity does not match the old Run.",
		},
		{
			name: "missing request identity hash",
			mutate: func(facts *RecoveryFacts) {
				facts.Executions[0].Status = model.AgentExecutionStatusSucceeded
				facts.Executions[0].RequestHash = ""
			},
			wantCode: RecoverySafetyExecutionUnconfirmed,
			wantZH:   "执行记录缺少请求身份 hash，不能证明是本次受信执行",
			wantEN:   "The execution record has no request identity hash, so it cannot be proven to be this trusted execution.",
		},
		{
			name: "historical execution without exit proof",
			mutate: func(facts *RecoveryFacts) {
				facts.Executions[0].Status = model.AgentExecutionStatusInterrupted
			},
			wantCode: RecoverySafetyExecutionUnconfirmed,
			wantZH:   "存在没有退出证明的历史执行，不能恢复",
			wantEN:   "A historical execution has no exit proof; the task cannot be recovered.",
		},
		{
			name:     "head read unavailable",
			mutate:   func(facts *RecoveryFacts) { facts.HeadCheckUnavailable = true },
			wantCode: RecoverySafetyHeadCheckUnavailable,
			wantZH:   "无法读取当前 PR/MR head，不能确认任务是否已过时",
			wantEN:   "Unable to read the current PR/MR head, so it cannot be confirmed whether the task is stale.",
		},
		{
			name:     "head empty",
			mutate:   func(facts *RecoveryFacts) { facts.CurrentHeadSHA = "" },
			wantCode: RecoverySafetyHeadCheckUnavailable,
			wantZH:   "当前 PR/MR head 为空，不能确认任务是否已过时",
			wantEN:   "The current PR/MR head is empty, so it cannot be confirmed whether the task is stale.",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			facts := eligibleRecoveryFacts()
			facts.FailureInfo = &failure.Info{
				Version: failure.VersionV1, Stage: failure.StageProvider, Source: failure.SourceProvider,
				Code: failure.CodeProviderRateLimited, Summary: "provider failed",
			}
			testCase.mutate(&facts)

			english := evaluateTaskRecovery(facts, i18n.EN)
			chinese := evaluateTaskRecovery(facts, i18n.ZhCN)
			if english.ReasonCode != testCase.wantCode || chinese.ReasonCode != testCase.wantCode ||
				english.ReasonSummary != testCase.wantEN || chinese.ReasonSummary != testCase.wantZH {
				t.Fatalf("%s: recovery branch did not retain its reason: %#v / %#v", testCase.name, english, chinese)
			}
			if english.BlockRevision != chinese.BlockRevision || english.FailureSummary != chinese.FailureSummary {
				t.Fatal("localization changed recovery evidence")
			}
			if english.FailureSummary != "provider failed" {
				t.Fatalf("localization changed the raw failure summary: %q", english.FailureSummary)
			}
			if len(english.UnconfirmedExecutions) != len(chinese.UnconfirmedExecutions) {
				t.Fatalf("localization changed unconfirmed executions: %#v / %#v", english.UnconfirmedExecutions, chinese.UnconfirmedExecutions)
			}
		})
	}
}

func TestRecoverySummaryDoesNotExposeUpstreamDiagnostics(t *testing.T) {
	assertSummary := func(t *testing.T, facts RecoveryFacts, code, zh, en string) {
		t.Helper()
		chinese := evaluateTaskRecovery(facts, i18n.ZhCN)
		english := evaluateTaskRecovery(facts, i18n.EN)
		if chinese.ReasonCode != code || english.ReasonCode != code {
			t.Fatalf("reason code = %q / %q, want %q", chinese.ReasonCode, english.ReasonCode, code)
		}
		if chinese.ReasonSummary != zh || english.ReasonSummary != en {
			t.Fatalf("reason summary = %q / %q, want %q / %q", chinese.ReasonSummary, english.ReasonSummary, zh, en)
		}
		if strings.Contains(chinese.ReasonSummary, "synthetic failure") || strings.Contains(english.ReasonSummary, "synthetic failure") {
			t.Fatalf("reason summary leaked the upstream diagnostic: %q / %q", chinese.ReasonSummary, english.ReasonSummary)
		}
	}

	t.Run("repository lookup failure", func(t *testing.T) {
		facts := eligibleRecoveryFacts()
		repositoryID := "repo-1"
		facts.Task.RepositoryID = &repositoryID
		facts.Repository = nil
		facts.RepositoryLookupError = "repository lookup synthetic failure"
		assertSummary(t, facts, RecoverySafetyRepositoryLookupFailed,
			"仓库查询失败，无法确认任务前置条件",
			"Repository lookup failed, so the task prerequisites cannot be confirmed.")
	})

	t.Run("repository not bound", func(t *testing.T) {
		facts := eligibleRecoveryFacts()
		facts.Repository = nil
		facts.RepositoryLookupError = "repository lookup synthetic failure"
		assertSummary(t, facts, RecoverySafetyRepositoryNotBound,
			"任务缺少注册仓库绑定",
			"The task is not bound to a registered repository.")
	})

	t.Run("object state unavailable", func(t *testing.T) {
		facts := eligibleRecoveryFacts()
		facts.ObjectStateCheckRequired = true
		facts.ObjectStateUnavailable = true
		facts.ObjectStateError = "object read synthetic failure"
		assertSummary(t, facts, RecoverySafetyObjectStateUnavailable,
			"无法读取任务目标的开放状态",
			"Unable to read whether the task target is open.")
	})
}

func TestRecoveryCommandAssessmentKeepsDefaultLanguage(t *testing.T) {
	facts := eligibleRecoveryFacts()
	facts.Task.Status = model.TaskStatusRunning
	ctx := i18n.WithLocale(context.Background(), i18n.EN)

	commandReader := &recordingRecoveryFactsReader{facts: facts}
	command, err := AssessTaskRecovery(ctx, commandReader, facts.Task.TaskID)
	if err != nil {
		t.Fatalf("assess recovery command facts: %v", err)
	}
	if command.ReasonSummary != "任务当前状态为 running，只有 blocked 任务可以恢复" {
		t.Fatalf("write path did not keep the default language: %q", command.ReasonSummary)
	}
	if commandReader.locale != i18n.ZhCN {
		t.Fatalf("write path read facts with locale %q", commandReader.locale)
	}

	readReader := &recordingRecoveryFactsReader{facts: facts}
	orchestrator := &Orchestrator{recoveryReader: readReader}
	read, err := orchestrator.AssessTaskRecovery(ctx, facts.Task.TaskID)
	if err != nil {
		t.Fatalf("assess recovery read facts: %v", err)
	}
	if read.ReasonSummary != "The task is currently running; only blocked tasks can be recovered." {
		t.Fatalf("read path did not follow the request language: %q", read.ReasonSummary)
	}
	if readReader.locale != i18n.EN {
		t.Fatalf("read path requested locale %q", readReader.locale)
	}
	if read.ReasonCode != command.ReasonCode || read.BlockRevision != command.BlockRevision {
		t.Fatalf("localization changed the recovery decision: %#v / %#v", command, read)
	}
}

func TestRecoveryCheckUnavailableLocaleKeepsEachBranch(t *testing.T) {
	facts := eligibleRecoveryFacts()
	ctx := i18n.WithLocale(context.Background(), i18n.EN)

	missingCommand, err := AssessTaskRecovery(ctx, nil, facts.Task.TaskID)
	if err == nil {
		t.Fatal("a nil reader must be reported")
	}
	if missingCommand.ReasonCode != RecoverySafetyCheckUnavailable || missingCommand.ReasonSummary != "恢复安全检查不可用" {
		t.Fatalf("default missing reader = %#v", missingCommand)
	}
	missingRead, err := (&Orchestrator{}).AssessTaskRecovery(ctx, facts.Task.TaskID)
	if err == nil {
		t.Fatal("a nil reader must be reported")
	}
	if missingRead.ReasonCode != RecoverySafetyCheckUnavailable || missingRead.ReasonSummary != "The recovery safety check is unavailable." {
		t.Fatalf("english missing reader = %#v", missingRead)
	}

	failingReader := &recordingRecoveryFactsReader{err: errors.New("reader synthetic failure")}
	failingCommand, err := AssessTaskRecovery(ctx, failingReader, facts.Task.TaskID)
	if err == nil {
		t.Fatal("a failing reader must be reported")
	}
	if failingCommand.ReasonCode != RecoverySafetyCheckUnavailable || failingCommand.ReasonSummary != "恢复安全检查暂不可用，请稍后重试" {
		t.Fatalf("default failing reader = %#v", failingCommand)
	}
	failingRead, err := (&Orchestrator{recoveryReader: failingReader}).AssessTaskRecovery(ctx, facts.Task.TaskID)
	if err == nil {
		t.Fatal("a failing reader must be reported")
	}
	if failingRead.ReasonCode != RecoverySafetyCheckUnavailable || failingRead.ReasonSummary != "The recovery safety check is temporarily unavailable. Try again later." {
		t.Fatalf("english failing reader = %#v", failingRead)
	}
}

type recordingRecoveryFactsReader struct {
	facts  RecoveryFacts
	err    error
	locale i18n.Locale
}

func (reader *recordingRecoveryFactsReader) Read(ctx context.Context, _ string) (RecoveryFacts, error) {
	reader.locale = i18n.FromContext(ctx)
	return reader.facts, reader.err
}
