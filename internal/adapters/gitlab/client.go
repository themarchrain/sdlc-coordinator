package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"sdlc-coordinator/internal/adapters/codehost"
)

const maxErrorResponseBodyBytes = 64 * 1024

type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

type Option func(*Client)

func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		c.httpClient = httpClient
	}
}

func NewClient(baseURL, token string, opts ...Option) *Client {
	client := &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		httpClient: http.DefaultClient,
	}

	for _, opt := range opts {
		opt(client)
	}

	if client.httpClient == nil {
		client.httpClient = http.DefaultClient
	}

	return client
}

type CreateIssueRequest = codehost.CreateIssueRequest
type CreateMergeRequestRequest = codehost.CreateMergeRequestRequest
type CreateNoteRequest = codehost.CreateNoteRequest
type SetLabelsRequest = codehost.SetLabelsRequest
type Issue = codehost.Issue
type MergeRequest = codehost.MergeRequest
type Note = codehost.Note

type Project struct {
	ID                int    `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	DefaultBranch     string `json:"default_branch"`
}

type StatusError struct {
	Method     string
	Path       string
	Status     string
	StatusCode int
	Body       string
	Truncated  bool
}

func (e *StatusError) Error() string {
	if e == nil {
		return "gitlab status error"
	}
	return fmt.Sprintf("gitlab %s %s: %s: %s", e.Method, e.Path, e.Status, strings.TrimSpace(e.Body))
}

func StatusCode(err error) int {
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode
	}
	return 0
}

func (c *Client) GetProject(ctx context.Context, pathOrID string) (*Project, error) {
	var project Project
	if err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v4/projects/%s", url.PathEscape(pathOrID)), nil, &project); err != nil {
		return nil, err
	}
	return &project, nil
}

func (c *Client) CreateIssue(ctx context.Context, projectID string, req codehost.CreateIssueRequest) (*codehost.Issue, error) {
	payload := map[string]any{
		"title":       req.Title,
		"description": req.Description,
		"labels":      strings.Join(req.Labels, ","),
	}

	var issue codehost.Issue
	if err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v4/projects/%s/issues", url.PathEscape(projectID)), payload, &issue); err != nil {
		return nil, err
	}
	return &issue, nil
}

func (c *Client) CreateMergeRequest(ctx context.Context, projectID string, req codehost.CreateMergeRequestRequest) (*codehost.MergeRequest, error) {
	payload := map[string]any{
		"title":                req.Title,
		"description":          req.Description,
		"source_branch":        req.SourceBranch,
		"target_branch":        req.TargetBranch,
		"remove_source_branch": req.RemoveSourceBranch,
		"labels":               strings.Join(req.Labels, ","),
	}

	var mr codehost.MergeRequest
	if err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v4/projects/%s/merge_requests", url.PathEscape(projectID)), payload, &mr); err != nil {
		return nil, err
	}
	return &mr, nil
}

type gitLabMergeRequestResponse struct {
	IID                 int    `json:"iid"`
	WebURL              string `json:"web_url"`
	SourceBranch        string `json:"source_branch"`
	TargetBranch        string `json:"target_branch"`
	HeadSHA             string `json:"sha"`
	State               string `json:"state"`
	MergeCommitSHA      string `json:"merge_commit_sha"`
	SquashCommitSHA     string `json:"squash_commit_sha"`
	HasConflicts        bool   `json:"has_conflicts"`
	DetailedMergeStatus string `json:"detailed_merge_status"`
	MergeStatus         string `json:"merge_status"`
}

func (raw *gitLabMergeRequestResponse) commitSHA() string {
	if sha := strings.TrimSpace(raw.MergeCommitSHA); sha != "" {
		return sha
	}
	return strings.TrimSpace(raw.SquashCommitSHA)
}

func (raw *gitLabMergeRequestResponse) mergeRequest() *codehost.MergeRequest {
	state := codehost.NormalizeMergeRequestState(raw.State, false)
	return &codehost.MergeRequest{
		IID:            raw.IID,
		WebURL:         raw.WebURL,
		SourceBranch:   raw.SourceBranch,
		TargetBranch:   raw.TargetBranch,
		HeadSHA:        strings.TrimSpace(raw.HeadSHA),
		State:          state,
		Merged:         state == codehost.MergeRequestStateMerged,
		MergeCommitSHA: raw.commitSHA(),
	}
}

// GetMergeRequest 读取 MR 详情(分支与 HEAD);repo 传 project id 或
// path-with-namespace,与 github/gitea 客户端同名方法形态一致。
func (c *Client) GetMergeRequest(ctx context.Context, repo string, mrIID int) (*codehost.MergeRequest, error) {
	var raw gitLabMergeRequestResponse
	if err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d", url.PathEscape(repo), mrIID), nil, &raw); err != nil {
		return nil, mapMergeStatusError(err)
	}
	return raw.mergeRequest(), nil
}

var _ codehost.MergeRequestMerger = (*Client)(nil)

func mapMergeStatusError(err error) error {
	if codehost.IsTransientRejection(err) || codehost.IsAmbiguousError(err) {
		return err
	}
	var status *StatusError
	if !errors.As(err, &status) {
		return err
	}
	switch {
	case status.StatusCode == http.StatusConflict:
		return fmt.Errorf("%w: %s", codehost.ErrMergeHeadMismatch, status.Error())
	case status.StatusCode >= http.StatusBadRequest && status.StatusCode < http.StatusInternalServerError:
		return fmt.Errorf("%w: %s", codehost.ErrMergeRejected, status.Error())
	}
	return err
}

func (c *Client) MergePullRequest(ctx context.Context, repo string, mrIID int, req codehost.MergePullRequestRequest) (*codehost.MergePullRequestResult, error) {
	headSHA := strings.TrimSpace(req.ExpectedHeadSHA)
	if headSHA == "" {
		return nil, fmt.Errorf("gitlab merge request expected head sha is required")
	}
	method := strings.ToLower(strings.TrimSpace(req.MergeMethod))
	if method != "" && method != "merge" && method != "squash" {
		return nil, fmt.Errorf("gitlab merge request merge method %q is not supported", req.MergeMethod)
	}
	payload := map[string]any{
		"sha":                         headSHA,
		"should_remove_source_branch": false,
	}
	messageKey := "merge_commit_message"
	if method == "squash" {
		payload["squash"] = true
		messageKey = "squash_commit_message"
	}
	hasTitle := strings.TrimSpace(req.CommitTitle) != ""
	hasMessage := strings.TrimSpace(req.CommitMessage) != ""
	switch {
	case hasTitle && hasMessage:
		payload[messageKey] = req.CommitTitle + "\n\n" + req.CommitMessage
	case hasTitle:
		payload[messageKey] = req.CommitTitle
	case hasMessage:
		payload[messageKey] = req.CommitMessage
	}

	var raw gitLabMergeRequestResponse
	path := fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d/merge", url.PathEscape(repo), mrIID)
	if err := c.doJSON(ctx, http.MethodPut, path, payload, &raw); err != nil {
		if conflictErr := c.classifyMergeConflict(ctx, repo, mrIID, err); conflictErr != nil {
			return nil, conflictErr
		}
		return nil, mapMergeStatusError(err)
	}
	state := codehost.NormalizeMergeRequestState(raw.State, false)
	return &codehost.MergePullRequestResult{
		Merged:          state == codehost.MergeRequestStateMerged,
		MergedCommitSHA: raw.commitSHA(),
	}, nil
}

// classifyMergeConflict 仅在平台拒绝信号能确认目标分支冲突时返回哨兵。
// GitLab 的 405/406/422 也覆盖草稿、检查未完成、审批未满足与 need_rebase,
// 必须回读实时 MR 确认为开放态且存在内容冲突才能判定为冲突。
func (c *Client) classifyMergeConflict(ctx context.Context, repo string, mrIID int, err error) error {
	var status *StatusError
	if !errors.As(err, &status) || status.Truncated {
		return nil
	}
	switch status.StatusCode {
	case http.StatusMethodNotAllowed, http.StatusNotAcceptable, http.StatusUnprocessableEntity:
	default:
		return nil
	}
	var raw gitLabMergeRequestResponse
	path := fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d?with_merge_status_recheck=true", url.PathEscape(repo), mrIID)
	if readErr := c.doJSON(ctx, http.MethodGet, path, nil, &raw); readErr != nil {
		return nil
	}
	if codehost.NormalizeMergeRequestState(raw.State, false) != codehost.MergeRequestStateOpen {
		return nil
	}
	if !raw.HasConflicts && !strings.EqualFold(strings.TrimSpace(raw.DetailedMergeStatus), "conflict") {
		return nil
	}
	return fmt.Errorf("%w: %s", codehost.ErrMergeConflict, status.Error())
}

func (c *Client) CreateIssueNote(ctx context.Context, projectID string, issueIID int, req codehost.CreateNoteRequest) (*codehost.Note, error) {
	var note codehost.Note
	if err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v4/projects/%s/issues/%d/notes", url.PathEscape(projectID), issueIID), map[string]any{
		"body": req.Body,
	}, &note); err != nil {
		return nil, err
	}
	return &note, nil
}

func (c *Client) CreateMergeRequestNote(ctx context.Context, projectID string, mrIID int, req codehost.CreateNoteRequest) (*codehost.Note, error) {
	var note codehost.Note
	if err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d/notes", url.PathEscape(projectID), mrIID), map[string]any{
		"body": req.Body,
	}, &note); err != nil {
		return nil, err
	}
	return &note, nil
}

func (c *Client) SetIssueLabels(ctx context.Context, projectID string, issueIID int, req codehost.SetLabelsRequest) (*codehost.Issue, error) {
	var issue codehost.Issue
	if err := c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/v4/projects/%s/issues/%d", url.PathEscape(projectID), issueIID), map[string]any{
		"labels": strings.Join(req.Labels, ","),
	}, &issue); err != nil {
		return nil, err
	}
	return &issue, nil
}

func (c *Client) SetMergeRequestLabels(ctx context.Context, projectID string, mrIID int, req codehost.SetLabelsRequest) (*codehost.MergeRequest, error) {
	var mr codehost.MergeRequest
	if err := c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d", url.PathEscape(projectID), mrIID), map[string]any{
		"labels": strings.Join(req.Labels, ","),
	}, &mr); err != nil {
		return nil, err
	}
	return &mr, nil
}

func (c *Client) AddMergeRequestLabels(ctx context.Context, projectID string, mrIID int, req codehost.SetLabelsRequest) (*codehost.MergeRequest, error) {
	var mr codehost.MergeRequest
	if err := c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d", url.PathEscape(projectID), mrIID), map[string]any{
		"add_labels": strings.Join(req.Labels, ","),
	}, &mr); err != nil {
		return nil, err
	}
	return &mr, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, in any, out any) error {
	var body io.Reader
	if in != nil {
		buf := &bytes.Buffer{}
		if err := json.NewEncoder(buf).Encode(in); err != nil {
			return fmt.Errorf("encode request body: %w", err)
		}
		body = buf
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("PRIVATE-TOKEN", c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return codehost.NewAmbiguousError(fmt.Errorf("perform request: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorResponseBodyBytes+1))
		truncated := len(data) > maxErrorResponseBodyBytes
		if truncated {
			data = data[:maxErrorResponseBodyBytes]
		}
		body := strings.TrimSpace(string(data))
		err := fmt.Errorf("gitlab %s %s: %s: %s", method, path, resp.Status, body)
		statusErr := &StatusError{
			Method:     method,
			Path:       path,
			Status:     resp.Status,
			StatusCode: resp.StatusCode,
			Body:       body,
			Truncated:  truncated,
		}
		if resp.StatusCode >= http.StatusInternalServerError {
			return codehost.NewAmbiguousError(err)
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout {
			return codehost.NewTransientRejection(statusErr)
		}
		if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError {
			return statusErr
		}
		return err
	}

	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		err := fmt.Errorf("decode response: %w", err)
		if isMutatingMethod(method) {
			return codehost.NewAmbiguousError(err)
		}
		return err
	}
	return nil
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
