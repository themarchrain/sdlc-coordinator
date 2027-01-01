package registeredrepo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"sdlc-coordinator/internal/adapters/github"
)

// LabelSpec 描述启用仓库前必须在远端代码平台存在的标签。
// Color 使用带前导 "#" 的 6 位十六进制颜色；各平台在适配层按自身要求转换。
type LabelSpec struct {
	Name        string
	Color       string
	Description string
}

// LabelSyncResult 记录一次必需标签检查中新建与已存在的标签名。
// Created/Existing 始终为非 nil 切片，保证 JSON 编码为 [] 而不是 null。
type LabelSyncResult struct {
	Created  []string `json:"created"`
	Existing []string `json:"existing"`
}

// LabelEnsurer 是按平台确保标签存在的端口。
type LabelEnsurer interface {
	EnsureLabels(ctx context.Context, baseURL, token, pathWithNamespace string, specs []LabelSpec) (LabelSyncResult, error)
}

// RequiredLabels 是启用仓库前需要在远端代码平台确保存在的标签集合。
// 此处是唯一声明源；逻辑与展示端均按切片长度动态处理，不硬编码标签数量。
var RequiredLabels = []LabelSpec{
	{
		Name:        "developer-agent",
		Color:       "#8cec7e",
		Description: "The developer agent will take over the relevant issues.",
	},
	{
		Name:        "reviewer-agent",
		Color:       "#8bfe23",
		Description: "The reviewer agent will take over the relevant issues.",
	},
}

const giteaLabelPageSize = 50

// NewLabelEnsurer 按 provider 返回平台标签同步实现。
func NewLabelEnsurer(provider string, httpClient *http.Client) LabelEnsurer {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	switch NormalizeProvider(provider) {
	case "github":
		return &githubLabelEnsurer{httpClient: httpClient}
	case "gitlab":
		return &gitlabLabelEnsurer{httpClient: httpClient}
	case "gitea":
		return &giteaLabelEnsurer{httpClient: httpClient}
	default:
		return unsupportedLabelEnsurer{provider: provider}
	}
}

type unsupportedLabelEnsurer struct {
	provider string
}

func (ensurer unsupportedLabelEnsurer) EnsureLabels(context.Context, string, string, string, []LabelSpec) (LabelSyncResult, error) {
	return emptyLabelSyncResult(), fmt.Errorf("label sync is not supported for provider %q", ensurer.provider)
}

func emptyLabelSyncResult() LabelSyncResult {
	return LabelSyncResult{Created: []string{}, Existing: []string{}}
}

func splitRepositoryPath(pathWithNamespace string) (string, string, error) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(pathWithNamespace), "/"), "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("repository path must be owner/repo, got %q", pathWithNamespace)
	}
	return parts[0], parts[1], nil
}

func labelRequestHeaders(provider, token string) map[string]string {
	headers := map[string]string{"Accept": "application/json"}
	token = strings.TrimSpace(token)
	if token != "" {
		switch provider {
		case "github":
			headers["Authorization"] = "Bearer " + token
		case "gitlab":
			headers["PRIVATE-TOKEN"] = token
		case "gitea":
			headers["Authorization"] = "token " + token
		}
	}
	return headers
}

func doLabelRequest(ctx context.Context, client *http.Client, method, endpoint string, headers map[string]string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, fmt.Errorf("encode request body: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, fmt.Errorf("create request: %w", err)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("request failed: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, nil, fmt.Errorf("read response: %w", err)
	}
	return response.StatusCode, data, nil
}

func labelStatusError(provider string, status int, body []byte) error {
	detail := strings.TrimSpace(string(body))
	if len(detail) > 512 {
		detail = detail[:512]
	}
	if detail == "" {
		return fmt.Errorf("%s label API status %d (%s)", provider, status, http.StatusText(status))
	}
	return fmt.Errorf("%s label API status %d (%s): %s", provider, status, http.StatusText(status), detail)
}

func decodeLabelNames(body []byte) (map[string]bool, int, error) {
	var labels []struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(body, &labels); err != nil {
		return nil, 0, fmt.Errorf("decode labels response: %w", err)
	}
	names := make(map[string]bool, len(labels))
	for _, label := range labels {
		name := label.Name
		if name == "" {
			name = label.Title
		}
		if name != "" {
			names[name] = true
		}
	}
	return names, len(labels), nil
}

// githubLabelEnsurer 通过 GitHub REST API 检查并创建标签。
type githubLabelEnsurer struct {
	httpClient *http.Client
}

func (ensurer *githubLabelEnsurer) EnsureLabels(ctx context.Context, baseURL, token, pathWithNamespace string, specs []LabelSpec) (LabelSyncResult, error) {
	result := emptyLabelSyncResult()
	owner, repo, err := splitRepositoryPath(pathWithNamespace)
	if err != nil {
		return result, err
	}
	base := github.APIBaseURL(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if base == "" {
		return result, fmt.Errorf("github base URL is not configured")
	}
	headers := labelRequestHeaders("github", token)
	labelsEndpoint := base + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/labels"
	for _, spec := range specs {
		lookupEndpoint := labelsEndpoint + "/" + url.PathEscape(spec.Name)
		status, body, err := doLabelRequest(ctx, ensurer.httpClient, http.MethodGet, lookupEndpoint, headers, nil)
		if err != nil {
			return result, fmt.Errorf("github lookup label %q: %w", spec.Name, err)
		}
		switch status {
		case http.StatusOK:
			result.Existing = append(result.Existing, spec.Name)
			continue
		case http.StatusNotFound:
		default:
			return result, fmt.Errorf("github lookup label %q: %w", spec.Name, labelStatusError("github", status, body))
		}

		payload := map[string]any{
			"name":        spec.Name,
			"color":       strings.TrimPrefix(spec.Color, "#"),
			"description": spec.Description,
		}
		createStatus, createBody, err := doLabelRequest(ctx, ensurer.httpClient, http.MethodPost, labelsEndpoint, headers, payload)
		if err != nil {
			return result, fmt.Errorf("github create label %q: %w", spec.Name, err)
		}
		switch {
		case createStatus == http.StatusCreated || createStatus == http.StatusOK:
			result.Created = append(result.Created, spec.Name)
		case createStatus == http.StatusUnprocessableEntity && githubLabelAlreadyExists(createBody):
			result.Existing = append(result.Existing, spec.Name)
		default:
			return result, fmt.Errorf("github create label %q: %w", spec.Name, labelStatusError("github", createStatus, createBody))
		}
	}
	return result, nil
}

func githubLabelAlreadyExists(body []byte) bool {
	var payload struct {
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return false
	}
	for _, item := range payload.Errors {
		if item.Code == "already_exists" {
			return true
		}
	}
	return false
}

// gitlabLabelEnsurer 通过 GitLab REST API 检查并创建标签。
type gitlabLabelEnsurer struct {
	httpClient *http.Client
}

func (ensurer *gitlabLabelEnsurer) EnsureLabels(ctx context.Context, baseURL, token, pathWithNamespace string, specs []LabelSpec) (LabelSyncResult, error) {
	result := emptyLabelSyncResult()
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return result, fmt.Errorf("gitlab base URL is not configured")
	}
	project := url.PathEscape(strings.Trim(strings.TrimSpace(pathWithNamespace), "/"))
	if project == "" {
		return result, fmt.Errorf("repository path is not configured")
	}
	headers := labelRequestHeaders("gitlab", token)
	labelsEndpoint := base + "/api/v4/projects/" + project + "/labels"
	for _, spec := range specs {
		query := url.Values{"search": {spec.Name}}.Encode()
		status, body, err := doLabelRequest(ctx, ensurer.httpClient, http.MethodGet, labelsEndpoint+"?"+query, headers, nil)
		if err != nil {
			return result, fmt.Errorf("gitlab lookup label %q: %w", spec.Name, err)
		}
		if status != http.StatusOK {
			return result, fmt.Errorf("gitlab lookup label %q: %w", spec.Name, labelStatusError("gitlab", status, body))
		}
		names, _, err := decodeLabelNames(body)
		if err != nil {
			return result, fmt.Errorf("gitlab lookup label %q: %w", spec.Name, err)
		}
		if names[spec.Name] {
			result.Existing = append(result.Existing, spec.Name)
			continue
		}

		payload := map[string]any{
			"name":        spec.Name,
			"color":       spec.Color,
			"description": spec.Description,
		}
		createStatus, createBody, err := doLabelRequest(ctx, ensurer.httpClient, http.MethodPost, labelsEndpoint, headers, payload)
		if err != nil {
			return result, fmt.Errorf("gitlab create label %q: %w", spec.Name, err)
		}
		switch createStatus {
		case http.StatusCreated, http.StatusOK:
			result.Created = append(result.Created, spec.Name)
		case http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity:
			result.Existing = append(result.Existing, spec.Name)
		default:
			return result, fmt.Errorf("gitlab create label %q: %w", spec.Name, labelStatusError("gitlab", createStatus, createBody))
		}
	}
	return result, nil
}

// giteaLabelEnsurer 通过 Gitea REST API 分页列出标签并创建缺失项。
type giteaLabelEnsurer struct {
	httpClient *http.Client
}

func (ensurer *giteaLabelEnsurer) EnsureLabels(ctx context.Context, baseURL, token, pathWithNamespace string, specs []LabelSpec) (LabelSyncResult, error) {
	result := emptyLabelSyncResult()
	owner, repo, err := splitRepositoryPath(pathWithNamespace)
	if err != nil {
		return result, err
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return result, fmt.Errorf("gitea base URL is not configured")
	}
	headers := labelRequestHeaders("gitea", token)
	labelsEndpoint := base + "/api/v1/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/labels"

	existingNames := map[string]bool{}
	for page := 1; ; page++ {
		query := url.Values{
			"page":  {strconv.Itoa(page)},
			"limit": {strconv.Itoa(giteaLabelPageSize)},
		}.Encode()
		status, body, err := doLabelRequest(ctx, ensurer.httpClient, http.MethodGet, labelsEndpoint+"?"+query, headers, nil)
		if err != nil {
			return result, fmt.Errorf("gitea list labels: %w", err)
		}
		if status != http.StatusOK {
			return result, fmt.Errorf("gitea list labels: %w", labelStatusError("gitea", status, body))
		}
		names, count, err := decodeLabelNames(body)
		if err != nil {
			return result, fmt.Errorf("gitea list labels: %w", err)
		}
		added := false
		for name := range names {
			if !existingNames[name] {
				existingNames[name] = true
				added = true
			}
		}
		if count < giteaLabelPageSize {
			break
		}
		if page > 1 && !added {
			break
		}
	}

	for _, spec := range specs {
		if existingNames[spec.Name] {
			result.Existing = append(result.Existing, spec.Name)
			continue
		}
		payload := map[string]any{
			"name":        spec.Name,
			"color":       spec.Color,
			"description": spec.Description,
		}
		createStatus, createBody, err := doLabelRequest(ctx, ensurer.httpClient, http.MethodPost, labelsEndpoint, headers, payload)
		if err != nil {
			return result, fmt.Errorf("gitea create label %q: %w", spec.Name, err)
		}
		switch createStatus {
		case http.StatusCreated, http.StatusOK:
			result.Created = append(result.Created, spec.Name)
			existingNames[spec.Name] = true
		case http.StatusUnprocessableEntity, http.StatusConflict:
			result.Existing = append(result.Existing, spec.Name)
			existingNames[spec.Name] = true
		default:
			return result, fmt.Errorf("gitea create label %q: %w", spec.Name, labelStatusError("gitea", createStatus, createBody))
		}
	}
	return result, nil
}
