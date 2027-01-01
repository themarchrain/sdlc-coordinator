package events

import (
	"strings"
	"testing"
)

const defaultConflictContext = "Resolve merge conflicts with the target branch and verify relevant tests."

type commentTarget struct {
	name      string
	normalize func(t *testing.T, body string) (*NormalizationResult, error)
}

func prCommentTargets() []commentTarget {
	return []commentTarget{
		{
			name: "github",
			normalize: func(t *testing.T, body string) (*NormalizationResult, error) {
				return GitHubNormalizer{}.Normalize(githubCommentPayload(true, body))
			},
		},
		{
			name: "gitlab",
			normalize: func(t *testing.T, body string) (*NormalizationResult, error) {
				raw := mutatedGitLabFixture(t, "merge_request_resume_note_created.json", func(payload map[string]any) {
					payload["object_attributes"].(map[string]any)["note"] = body
				})
				return NewGitLabNormalizer().Normalize(raw)
			},
		},
		{
			name: "gitea",
			normalize: func(t *testing.T, body string) (*NormalizationResult, error) {
				return GiteaNormalizer{}.Normalize(giteaCommentPayload(true, body))
			},
		},
	}
}

func issueCommentTargets() []commentTarget {
	return []commentTarget{
		{
			name: "github",
			normalize: func(t *testing.T, body string) (*NormalizationResult, error) {
				payload := strings.Replace(string(githubCommentPayload(false, body)),
					`"user": {"id": 3, "login": "reviewer1"}`, `"user": {"id": 71, "login": "author1"}`, 1)
				return GitHubNormalizer{}.Normalize([]byte(payload))
			},
		},
		{
			name: "gitlab",
			normalize: func(t *testing.T, body string) (*NormalizationResult, error) {
				raw := mutatedGitLabFixture(t, "issue_resume_note_created.json", func(payload map[string]any) {
					payload["object_attributes"].(map[string]any)["note"] = body
				})
				return NewGitLabNormalizer().Normalize(raw)
			},
		},
		{
			name: "gitea",
			normalize: func(t *testing.T, body string) (*NormalizationResult, error) {
				payload := strings.Replace(string(giteaCommentPayload(false, body)),
					`"user": {"id": 3, "login": "reviewer1", "full_name": "Reviewer One", "email": "reviewer@example.com"}`,
					`"user": {"id": 71, "login": "author1", "full_name": "Author One"}`, 1)
				return GiteaNormalizer{}.Normalize([]byte(payload))
			},
		},
	}
}

func TestIgnoreCommandIgnoresIssueAndMergeRequestCommentsAcrossPlatforms(t *testing.T) {
	bodies := []string{
		"/ignore",
		"/IGNORE please skip this follow-up",
		"\r\n  /ignore\twith trailing text\r\nsecond line",
	}
	for _, target := range append(issueCommentTargets(), prCommentTargets()...) {
		for _, body := range bodies {
			t.Run(target.name+"/"+strings.ReplaceAll(strings.TrimSpace(body), "\n", "_"), func(t *testing.T) {
				result, err := target.normalize(t, body)
				if err != nil {
					t.Fatalf("normalize: %v", err)
				}
				if !result.Ignored || result.IgnoreReason != "comment starts with /ignore" {
					t.Fatalf("expected /ignore to ignore comment, got %#v", result)
				}
				if result.Event != nil {
					t.Fatalf("ignored /ignore comment must not produce an event: %#v", result.Event)
				}
			})
		}
	}
}

func TestIgnoreCommandDoesNotMatchOtherTokensOrLaterLines(t *testing.T) {
	bodies := []string{
		"/ignored please",
		"/ignore: because",
		"please /ignore this",
		"first line\n/ignore",
		"Developer Agent: resume\n/ignore",
	}
	for _, body := range bodies {
		t.Run(strings.ReplaceAll(body, "\n", "_"), func(t *testing.T) {
			result, err := GitHubNormalizer{}.Normalize(githubCommentPayload(true, body))
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if result.Ignored {
				t.Fatalf("body must not be treated as /ignore, got %#v", result)
			}
			if result.Event == nil || result.Event.Kind != EventKindMergeRequestReworkRequested {
				t.Fatalf("expected ordinary rework event, got %#v", result)
			}
		})
	}
}

func TestConflictSlashCommandAliasesStartControlledMerge(t *testing.T) {
	aliases := map[string]string{
		"/fix-conflict":      "/fix-conflict",
		"/fix-conflicts":     "/fix-conflicts",
		"/resolve-conflict":  "/resolve-conflict",
		"/resolve-conflicts": "/resolve-conflicts",
		"/Fix-Conflict":      "/fix-conflict",
		"/RESOLVE-CONFLICTS": "/resolve-conflicts",
	}
	for input, canonical := range aliases {
		t.Run(input, func(t *testing.T) {
			result, err := GitHubNormalizer{}.Normalize(githubCommentPayload(true, input))
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if result.Ignored || result.Event == nil || result.Event.Kind != EventKindMergeRequestReworkRequested {
				t.Fatalf("expected rework event, got %#v", result)
			}
			metadata := result.Event.Metadata
			if metadata["sync_target_branch"] != true {
				t.Fatalf("expected sync_target_branch=true, got %#v", metadata)
			}
			if metadataString(metadata, "slash_command") != canonical {
				t.Fatalf("expected slash_command=%q, got %#v", canonical, metadata)
			}
			if metadataString(metadata, "resume_context") != defaultConflictContext {
				t.Fatalf("expected default conflict context, got %#v", metadata)
			}
		})
	}
}

func TestConflictSlashCommandPreservesFollowingTextAsContext(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		command string
		context string
	}{
		{
			name:    "same line trailing text",
			body:    "/fix-conflicts please keep both validations",
			command: "/fix-conflicts",
			context: "please keep both validations",
		},
		{
			name:    "subsequent lines",
			body:    "/resolve-conflict\nupdate both call sites\nrun focused tests",
			command: "/resolve-conflict",
			context: "update both call sites\nrun focused tests",
		},
		{
			name:    "crlf mixed",
			body:    "\r\n  /fix-conflict  keep retry path\r\n\r\nand add coverage  ",
			command: "/fix-conflict",
			context: "keep retry path\n\nand add coverage",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := GitHubNormalizer{}.Normalize(githubCommentPayload(true, tt.body))
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			metadata := result.Event.Metadata
			if metadataString(metadata, "slash_command") != tt.command || metadataString(metadata, "resume_context") != tt.context {
				t.Fatalf("unexpected metadata: %#v", metadata)
			}
		})
	}
}

func TestConflictSlashCommandSupportedOnAllPlatforms(t *testing.T) {
	for _, target := range prCommentTargets() {
		t.Run(target.name, func(t *testing.T) {
			result, err := target.normalize(t, "/fix-conflict")
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if result.Ignored || result.Event == nil || result.Event.Kind != EventKindMergeRequestReworkRequested {
				t.Fatalf("expected rework event, got %#v", result)
			}
			metadata := result.Event.Metadata
			if metadata["sync_target_branch"] != true || metadataString(metadata, "slash_command") != "/fix-conflict" {
				t.Fatalf("unexpected conflict command metadata: %#v", metadata)
			}
			if metadataString(metadata, "resume_context") != defaultConflictContext {
				t.Fatalf("unexpected resume context: %#v", metadata)
			}
		})
	}
}

func TestConflictSlashCommandIsNotRecognizedOnIssueComments(t *testing.T) {
	for _, target := range issueCommentTargets() {
		t.Run(target.name, func(t *testing.T) {
			result, err := target.normalize(t, "/fix-conflicts keep both sides")
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if result.Ignored || result.Event == nil || result.Event.Kind != EventKindDeveloperResumeRequested {
				t.Fatalf("expected ordinary issue resume event, got %#v", result)
			}
			if result.Event.Metadata["sync_target_branch"] != nil || metadataString(result.Event.Metadata, "slash_command") != "" {
				t.Fatalf("issue comment must not carry conflict sync metadata: %#v", result.Event.Metadata)
			}
			if metadataString(result.Event.Metadata, "resume_context") != "/fix-conflicts keep both sides" {
				t.Fatalf("issue comment should keep ordinary context, got %#v", result.Event.Metadata)
			}
		})
	}
}

func TestConflictSlashCommandRequiresWholeTokenOnFirstLine(t *testing.T) {
	bodies := []string{
		"/fix-conflictsfoo",
		"/fix-conflict:x",
		"please /fix-conflict",
		"intro line\n/fix-conflict",
	}
	for _, body := range bodies {
		t.Run(strings.ReplaceAll(body, "\n", "_"), func(t *testing.T) {
			result, err := GitHubNormalizer{}.Normalize(githubCommentPayload(true, body))
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if result.Ignored || result.Event == nil || result.Event.Kind != EventKindMergeRequestReworkRequested {
				t.Fatalf("expected ordinary rework event, got %#v", result)
			}
			if result.Event.Metadata["sync_target_branch"] != nil {
				t.Fatalf("non-matching token must not enable sync_target_branch: %#v", result.Event.Metadata)
			}
			if metadataString(result.Event.Metadata, "slash_command") != "" {
				t.Fatalf("non-matching token must not record slash_command: %#v", result.Event.Metadata)
			}
		})
	}
}
