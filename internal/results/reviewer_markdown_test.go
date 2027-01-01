package results

import (
	"strings"
	"testing"

	"sdlc-coordinator/internal/model"
)

func TestReviewerCommentHorizontalRuleBlankLines(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "missing blank lines before and after",
			input: "前言\n---\n## 一、摘要",
			want:  "前言\n\n---\n\n## 一、摘要",
		},
		{
			name:  "missing blank line before only",
			input: "前言\n---\n\n## 一、摘要",
			want:  "前言\n\n---\n\n## 一、摘要",
		},
		{
			name:  "missing blank line after only",
			input: "前言\n\n---\n## 一、摘要",
			want:  "前言\n\n---\n\n## 一、摘要",
		},
		{
			name:  "already padded stays unchanged",
			input: "前言\n\n---\n\n## 一、摘要",
			want:  "前言\n\n---\n\n## 一、摘要",
		},
		{
			name:  "multiple horizontal rules",
			input: "甲\n---\n乙\n---\n丙",
			want:  "甲\n\n---\n\n乙\n\n---\n\n丙",
		},
		{
			name:  "multiple padded horizontal rules stay unchanged",
			input: "甲\n\n---\n\n乙\n\n---\n\n丙",
			want:  "甲\n\n---\n\n乙\n\n---\n\n丙",
		},
		{
			name:  "at document start",
			input: "---\n正文",
			want:  "---\n\n正文",
		},
		{
			name:  "at document end",
			input: "正文\n---",
			want:  "正文\n\n---",
		},
		{
			name:  "only horizontal rule",
			input: "---",
			want:  "---",
		},
		{
			name:  "document with trailing newline",
			input: "前言\n---\n正文\n",
			want:  "前言\n\n---\n\n正文\n",
		},
		{
			name:  "leading and trailing spaces preserved",
			input: "前言\n   ---   \n正文",
			want:  "前言\n\n   ---   \n\n正文",
		},
		{
			name:  "leading space and trailing tab preserved",
			input: "前言\n ---\t\n正文",
			want:  "前言\n\n ---\t\n\n正文",
		},
		{
			name:  "trailing space and tab preserved",
			input: "前言\n--- \t\n正文",
			want:  "前言\n\n--- \t\n\n正文",
		},
		{
			name:  "four space indented rule stays unchanged",
			input: "前言\n    ---\n正文",
			want:  "前言\n    ---\n正文",
		},
		{
			name:  "four space indented rule after blank stays unchanged",
			input: "前言\n\n    ---\n\n正文",
			want:  "前言\n\n    ---\n\n正文",
		},
		{
			name:  "non standalone markers stay unchanged",
			input: "表头\n| --- | --- |\n引用\n> ---\n文本\n--- foo\n分隔\n----\n标题\n===\n星号\n***",
			want:  "表头\n| --- | --- |\n引用\n> ---\n文本\n--- foo\n分隔\n----\n标题\n===\n星号\n***",
		},
		{
			name:  "crlf line endings gain blank lines and normalize to lf",
			input: "前言\r\n---\r\n## 一、摘要",
			want:  "前言\n\n---\n\n## 一、摘要",
		},
		{
			name:  "crlf without horizontal rule normalizes to lf",
			input: "前言\r\n正文\r\n",
			want:  "前言\n正文\n",
		},
		{
			name:  "lone cr line endings gain blank lines and normalize to lf",
			input: "前言\r---\r## 一、摘要",
			want:  "前言\n\n---\n\n## 一、摘要",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireNormalizedReviewerComment(t, tt.input, tt.want)
		})
	}
}

func TestReviewerCommentHorizontalRuleKeepsFencedCodeBlocks(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "yaml fence",
			input: "前言\n---\n```yaml\nkey: value\n---\nnext: value\n```\n正文",
			want:  "前言\n\n---\n\n```yaml\nkey: value\n---\nnext: value\n```\n正文",
		},
		{
			name:  "diff fence",
			input: "```diff\n context\n---\n+added\n```\n---\n尾",
			want:  "```diff\n context\n---\n+added\n```\n\n---\n\n尾",
		},
		{
			name:  "tilde fence",
			input: "前言\n---\n~~~~\n---\n~~~~\n正文",
			want:  "前言\n\n---\n\n~~~~\n---\n~~~~\n正文",
		},
		{
			name:  "four backtick fence contains three backtick lines and rules",
			input: "````markdown\n```\n---\n```\n---\n````\n正文",
			want:  "````markdown\n```\n---\n```\n---\n````\n正文",
		},
		{
			name:  "longer closing fence closes block",
			input: "```\n---\n`````\n正文\n---\n尾",
			want:  "```\n---\n`````\n正文\n\n---\n\n尾",
		},
		{
			name:  "mismatched fence character does not close block",
			input: "```yaml\n~~~\n---\n```\n正文",
			want:  "```yaml\n~~~\n---\n```\n正文",
		},
		{
			name:  "backtick in info string does not open fence",
			input: "```yaml `nested`\n---\n正文",
			want:  "```yaml `nested`\n\n---\n\n正文",
		},
		{
			name:  "indented fence with up to three spaces",
			input: "前言\n   ```\n---\n   ```\n正文",
			want:  "前言\n   ```\n---\n   ```\n正文",
		},
		{
			name:  "closing fence with trailing text does not close block",
			input: "```\n---\n``` trailing\n---\n```\n正文",
			want:  "```\n---\n``` trailing\n---\n```\n正文",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireNormalizedReviewerComment(t, tt.input, tt.want)
		})
	}
}

func TestReviewerContractNoNewChangesKeepsConclusionAfterNormalization(t *testing.T) {
	contract := NewReviewerContract()
	task, run := reviewerMarkdownFixture()
	const conclusion = "本轮无新增可审内容，不产生新的合并建议；以最近一次实质审查结论为准"
	body := "前言\n---\n\n## 六、审查结论\nAI Review 结论：" + conclusion
	input := &ReviewerResultInput{
		TaskID:      "task-1",
		RunID:       "run-1",
		Verdict:     "no_new_changes",
		Summary:     "no reviewable changes",
		TestSummary: "not run",
		CommentBody: body,
	}
	if err := contract.Validate(task, run, input); err != nil {
		t.Fatalf("validate no-new-changes reviewer input: %v", err)
	}
	result, err := contract.Normalize(task, run, input)
	if err != nil {
		t.Fatalf("normalize no-new-changes reviewer input: %v", err)
	}
	if result.Status != StatusSucceeded {
		t.Fatalf("unexpected status: %s", result.Status)
	}
	if len(result.NextTasks) != 0 {
		t.Fatalf("no-new-changes must not derive verification tasks, got %d", len(result.NextTasks))
	}
	if len(result.Writebacks) != 1 {
		t.Fatalf("expected one writeback, got %d", len(result.Writebacks))
	}
	body = result.Writebacks[0].Body
	want := "前言\n\n---\n\n## 六、审查结论\nAI Review 结论：" + conclusion
	if body != want {
		t.Fatalf("unexpected normalized body\n got: %q\nwant: %q", body, want)
	}
	if !strings.Contains(body, conclusion) {
		t.Fatalf("normalized body must preserve the conclusion, got %q", body)
	}
}

func reviewerMarkdownFixture() (*model.Task, *model.Run) {
	task, run := resultContractFixture("ReviewerWorker")
	task.ContextJSON = `{
		"project":{"path":"group/project"},
		"merge_request":{"iid":12,"review_mode":"incremental"}
	}`
	return task, run
}

func normalizeReviewerCommentBody(t *testing.T, verdict, body string) string {
	t.Helper()
	contract := NewReviewerContract()
	task, run := reviewerMarkdownFixture()
	input := &ReviewerResultInput{
		TaskID:      "task-1",
		RunID:       "run-1",
		Verdict:     verdict,
		Summary:     "review summary",
		TestSummary: "tests passed",
		CommentBody: body,
	}
	if err := contract.Validate(task, run, input); err != nil {
		t.Fatalf("validate reviewer input: %v", err)
	}
	result, err := contract.Normalize(task, run, input)
	if err != nil {
		t.Fatalf("normalize reviewer input: %v", err)
	}
	if len(result.Writebacks) != 1 {
		t.Fatalf("expected one reviewer writeback, got %d", len(result.Writebacks))
	}
	return result.Writebacks[0].Body
}

func requireNormalizedReviewerComment(t *testing.T, input, want string) {
	t.Helper()
	got := normalizeReviewerCommentBody(t, "approved", input)
	if got != want {
		t.Fatalf("unexpected normalized comment body\ninput: %q\n  got: %q\n want: %q", input, got, want)
	}
	if again := normalizeReviewerCommentBody(t, "approved", got); again != got {
		t.Fatalf("normalization must be idempotent\n first: %q\nsecond: %q", got, again)
	}
}
