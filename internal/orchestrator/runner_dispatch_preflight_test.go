package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/runner"
)

type preflightGuardCall struct {
	revision int64
	provider string
	api      string
}

type recordingDispatchRevisionGuard struct {
	calls         []preflightGuardCall
	staleRevision int64
}

func (g *recordingDispatchRevisionGuard) CheckDispatchRevision(_ context.Context, revision int64, provider, api string) error {
	g.calls = append(g.calls, preflightGuardCall{revision: revision, provider: provider, api: api})
	if g.staleRevision > 0 && revision != g.staleRevision {
		return ErrDispatchRevisionStale
	}
	return nil
}

func (g *recordingDispatchRevisionGuard) WithDispatchIntent(ctx context.Context, revision int64, provider, api string, persist func(context.Context) error) error {
	if err := g.CheckDispatchRevision(ctx, revision, provider, api); err != nil {
		return err
	}
	return persist(ctx)
}

func TestRunnerDispatchPreflightResolvesTaskRoleSelection(t *testing.T) {
	settings := ReviewerRunnerSettings{
		Provider:    runner.ProviderConfig{Name: "codex-cli", Revision: 9},
		TaskTimeout: time.Minute,
	}
	cases := []struct {
		name     string
		resolver func(string) (runner.ProviderConfig, error)
		guard    *recordingDispatchRevisionGuard
		wantErr  error
	}{
		{
			name: "role provider has no connected slot",
			resolver: slotResolverStub(map[string]runner.ProviderConfig{
				"codex-cli": {API: "openai-responses", BaseURL: "https://responses.example", Model: "responses-model"},
			}, 9),
			guard:   &recordingDispatchRevisionGuard{},
			wantErr: errResolverUnsupported,
		},
		{
			name: "role provider carries a stale revision",
			resolver: func(cli string) (runner.ProviderConfig, error) {
				switch cli {
				case "codex-cli":
					return runner.ProviderConfig{Name: "codex-cli", API: "openai-responses", Revision: 9}, nil
				case "claude-cli":
					return runner.ProviderConfig{Name: "claude-cli", API: "anthropic-messages", Revision: 8}, nil
				default:
					return runner.ProviderConfig{}, errResolverUnsupported
				}
			},
			guard:   &recordingDispatchRevisionGuard{staleRevision: 9},
			wantErr: ErrDispatchRevisionStale,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			tasks, runs := newTickRepositories(t)
			var roles []string
			lookup := func(_ context.Context, role string) RunnerSelection {
				roles = append(roles, role)
				switch role {
				case "ReviewerWorker":
					return RunnerSelection{Provider: "claude-cli", Effort: "xhigh"}
				case "DeveloperWorker":
					return RunnerSelection{Provider: "codex-cli", Effort: "high"}
				default:
					return RunnerSelection{}
				}
			}
			orch := New(tasks, runs, WithRunnerDispatchPreflight(tc.guard, lookup, tc.resolver))
			reviewerTask := &model.Task{
				TaskID: "task-preflight-reviewer", DedupeKey: "task-preflight-reviewer",
				Type: "review_mr", Role: "ReviewerWorker", Status: model.TaskStatusPending,
			}
			developerTask := &model.Task{
				TaskID: "task-preflight-developer", DedupeKey: "task-preflight-developer",
				Type: "develop_from_issue", Role: "DeveloperWorker", Status: model.TaskStatusPending,
			}
			if err := tasks.Create(ctx, reviewerTask); err != nil {
				t.Fatal(err)
			}
			if err := tasks.Create(ctx, developerTask); err != nil {
				t.Fatal(err)
			}

			if _, _, err := orch.startRunnerRun(ctx, reviewerTask, settings); !errors.Is(err, tc.wantErr) {
				t.Fatalf("reviewer preflight error = %v, want %v", err, tc.wantErr)
			}
			reloadedReviewer, err := tasks.GetByTaskID(ctx, reviewerTask.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if reloadedReviewer.Status != model.TaskStatusPending || reloadedReviewer.CurrentRunID != nil {
				t.Fatalf("rejected reviewer preflight must not start a run: %#v", reloadedReviewer)
			}

			run, _, err := orch.startRunnerRun(ctx, developerTask, settings)
			if err != nil {
				t.Fatalf("developer dispatch must not be affected by the reviewer preflight: %v", err)
			}
			if run == nil || run.WorkerRole != "DeveloperWorker" {
				t.Fatalf("unexpected developer run: %#v", run)
			}
			if len(roles) != 2 || roles[0] != "ReviewerWorker" || roles[1] != "DeveloperWorker" {
				t.Fatalf("preflight lookup roles = %v, want [ReviewerWorker DeveloperWorker]", roles)
			}
			last := tc.guard.calls[len(tc.guard.calls)-1]
			if last.provider != "codex-cli" || last.api != "openai-responses" || last.revision != 9 {
				t.Fatalf("developer preflight guard call = %+v, want codex-cli openai-responses revision 9", last)
			}
		})
	}
}
