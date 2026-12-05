package workers

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"sdlc-coordinator/internal/agent"
	"sdlc-coordinator/internal/model"
)

// reviewerGoldenFixture is the frozen input for the reviewer prompt golden
// file. Changing it changes the golden on purpose, never to hide a prompt
// drift in the ordinary (no template) review path.
func reviewerGoldenFixture() (*model.Task, *model.Run) {
	runID := "run-golden-reviewer"
	task := &model.Task{
		TaskID:             "task-golden-reviewer",
		DedupeKey:          "github:mr-review:group/project:7:headsha",
		Type:               "review_mr",
		Role:               "ReviewerWorker",
		TargetRepo:         "group/project",
		SourceRepo:         "group/project",
		Objective:          "review the merge request and return a verdict",
		AcceptanceCriteria: "return a verdict\nlist evidence for each finding",
		Status:             model.TaskStatusRunning,
		CurrentRunID:       &runID,
		ContextJSON:        `{"merge_request":{"iid":7,"review_mode":"full","source_branch":"feature/review","target_branch":"main","head_sha":"headsha","base_sha":"basesha"},"repos":[{"name":"project","url":"https://github.example/group/project.git","branch":"feature/review","access":"readable"}]}`,
	}
	run := &model.Run{RunID: runID, TaskID: task.TaskID, WorkerRole: task.Role, Status: model.RunStatusRunning}
	return task, run
}

func TestReviewerPromptUnchangedWithoutTemplate(t *testing.T) {
	task, run := reviewerGoldenFixture()
	bundle, err := BuildReviewerRunnerTaskBundle(task, run)
	if err != nil {
		t.Fatalf("build reviewer task bundle: %v", err)
	}
	files, err := agent.RenderTaskBundle(bundle)
	if err != nil {
		t.Fatalf("render task bundle: %v", err)
	}
	got := files[agent.PromptFileName]
	if bytes.Contains(got, []byte("审查方法模板")) {
		t.Fatal("reviewer prompt without a template must not carry a template pointer block")
	}
	want, err := os.ReadFile(filepath.Join("testdata", "reviewer_prompt.golden"))
	if err != nil {
		t.Fatalf("read reviewer prompt golden: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("reviewer prompt changed without a template:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
