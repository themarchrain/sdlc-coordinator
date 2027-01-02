// Package runnerpool 实现租户 runner 池：任务 →
// 租户 → 端点池 → 共享游标轮询。控制面 runner_instances 是唯一数据源；未绑定
// Runner 的租户池为空，派发返回 ErrRunnerPoolEmpty。隔离要求：同一租户的池互
// 不交叉，同一 Runner 实例通过单一归属行物理独占。
package runnerpool

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
)

// ErrRunnerPoolEmpty 报告任务所属租户没有可派发的 Runner 端点。
var ErrRunnerPoolEmpty = orchestrator.ErrRunnerPoolEmpty

// TaskTenantResolver 解析任务所属租户（派发路由第一跳）。
type TaskTenantResolver interface {
	ResolveTenant(ctx context.Context, task *model.Task) (uint, error)
}

// StaticTenantResolver 是占位实现：恒返回无租户（tenantID=0）→
// 空池语义。这是既有 SharedMainResolver 同款结构先行、行为等价模式。
type StaticTenantResolver struct{}

func (StaticTenantResolver) ResolveTenant(context.Context, *model.Task) (uint, error) {
	return 0, nil
}

// PoolSource 返回租户的 runner 端点池快照和共享游标位。
type PoolSource interface {
	ClaimPool(ctx context.Context, tenantID uint) ([]string, uint64, error)
}

// PoolLookup 是控制面 Runner 实例查询的窄端口；*controlplane.Service 天然满足。
type PoolLookup interface {
	ClaimRunnerPool(ctx context.Context, tenantID uint) ([]controlplane.RunnerInstance, uint64, error)
}

// ControlPlanePoolSource 租户池数据源：只读取控制面归属行，不做默认回退。
type ControlPlanePoolSource struct {
	lookup PoolLookup
}

// NewControlPlanePoolSource 构造仅读取控制面归属行的租户池数据源。
func NewControlPlanePoolSource(lookup PoolLookup) *ControlPlanePoolSource {
	return &ControlPlanePoolSource{lookup: lookup}
}

func (s *ControlPlanePoolSource) ClaimPool(ctx context.Context, tenantID uint) ([]string, uint64, error) {
	if tenantID == 0 {
		return nil, 0, nil
	}
	rows, slot, err := s.lookup.ClaimRunnerPool(ctx, tenantID)
	if err != nil {
		return nil, 0, err
	}
	endpoints := make([]string, 0, len(rows))
	for _, row := range rows {
		endpoints = append(endpoints, row.EndpointURL)
	}
	return endpoints, slot, nil
}

// Router 是 orchestrator.TenantRunnerRouter 的池实现：共享游标由控制面分配；
// 端点客户端按 URL 缓存复用。
type Router struct {
	mu      sync.Mutex
	clients map[string]orchestrator.ReviewerRunnerClient
	tenants TaskTenantResolver
	source  PoolSource
	factory func(endpoint string) orchestrator.ReviewerRunnerClient
}

func NewRouter(tenants TaskTenantResolver, source PoolSource, factory func(endpoint string) orchestrator.ReviewerRunnerClient) *Router {
	return &Router{clients: map[string]orchestrator.ReviewerRunnerClient{}, tenants: tenants, source: source, factory: factory}
}

func (r *Router) AttemptForTask(ctx context.Context, task *model.Task) (orchestrator.RunnerAttempt, error) {
	if r == nil {
		return orchestrator.RunnerAttempt{}, errors.New("runner pool router is not configured")
	}
	tenantID, err := r.tenants.ResolveTenant(ctx, task)
	if err != nil {
		return orchestrator.RunnerAttempt{}, fmt.Errorf("resolve task tenant: %w", err)
	}
	endpoints, slot, err := r.source.ClaimPool(ctx, tenantID)
	if err != nil {
		return orchestrator.RunnerAttempt{}, fmt.Errorf("claim runner pool: %w", err)
	}
	if len(endpoints) == 0 {
		return orchestrator.RunnerAttempt{}, ErrRunnerPoolEmpty
	}
	return r.attempt(int(slot%uint64(len(endpoints))), endpoints), nil
}

func (r *Router) ClientForEndpoint(endpoint string) (orchestrator.ReviewerRunnerClient, bool) {
	if r == nil {
		return nil, false
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, false
	}
	return r.client(endpoint), true
}

// attempt 从共享游标选首个端点；Next() 只沿本次池快照推进。
func (r *Router) attempt(index int, endpoints []string) orchestrator.RunnerAttempt {
	var build func(i int) (orchestrator.RunnerAttempt, bool)
	build = func(i int) (orchestrator.RunnerAttempt, bool) {
		if i >= len(endpoints) {
			return orchestrator.RunnerAttempt{}, false
		}
		endpoint := endpoints[(index+i)%len(endpoints)]
		return orchestrator.NewRunnerAttempt(
			r.client(endpoint),
			endpoint,
			func() (orchestrator.RunnerAttempt, bool) { return build(i + 1) },
		), true
	}
	attempt, _ := build(0)
	return attempt
}

func (r *Router) client(endpoint string) orchestrator.ReviewerRunnerClient {
	r.mu.Lock()
	defer r.mu.Unlock()
	if client, ok := r.clients[endpoint]; ok {
		return client
	}
	client := r.factory(endpoint)
	r.clients[endpoint] = client
	return client
}
