package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"sdlc-coordinator/internal/adapters/agentrunner"
	"sdlc-coordinator/internal/admin"
	"sdlc-coordinator/internal/config"
	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/events"
	handlers "sdlc-coordinator/internal/http/handlers"
	"sdlc-coordinator/internal/instance"
	"sdlc-coordinator/internal/model"
	"sdlc-coordinator/internal/orchestrator"
	"sdlc-coordinator/internal/orgconfig"
	"sdlc-coordinator/internal/registeredrepo"
	"sdlc-coordinator/internal/requirements"
	"sdlc-coordinator/internal/resulttoken"
	"sdlc-coordinator/internal/reviewtemplate"
	"sdlc-coordinator/internal/runner"
	"sdlc-coordinator/internal/runnerpool"
	"sdlc-coordinator/internal/store/repository"
	"sdlc-coordinator/internal/tenantdb"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// engineShared 汇总跨引擎共享的平台级装配依赖：出网客户端、控制面、
// 密钥与配置——这些与具体库无关，全部引擎共用一份。
type engineShared struct {
	cfg                   config.Config
	logger                *zap.Logger
	control               *controlplane.Service
	poolSource            *runnerpool.ControlPlanePoolSource
	runnerClientFactory   func(endpoint string) orchestrator.ReviewerRunnerClient
	resultTokenSecret     []byte
	dispatchRevisionGuard orchestrator.DispatchRevisionGuard
	reviewTemplates       orchestrator.ReviewTemplateGate
	hotSettings           hotSettings
}

// tenantEngine 是一个业务库（平台主库或租户库）的完整执行引擎：
// 事件处理、任务编排、结果回传通道、需求同步全部落在本库句柄上。
// 引擎内部不知道「租户」概念——隔离完全由库句柄承担（红线：业务
// 模型无 tenant_id 列，业务代码无 tenant_id 过滤）。
type tenantEngine struct {
	tenantID     uint
	db           *gorm.DB
	store        *tenantdb.Store
	logger       *zap.Logger
	orgConfig    *orgconfig.Provider
	orch         *orchestrator.Orchestrator
	processor    *events.Processor
	requirements *requirements.Service
	mcpView      handlers.MCPEngineView
}

// staticTaskTenantResolver 把派发路由的租户解析固定为本引擎的租户：
// 引擎内任务的仓行必在本库，无需再经索引反查（旧的任务→平台库仓行
// 反查在真分库下必然落空）。
type staticTaskTenantResolver struct {
	tenantID uint
}

func (r staticTaskTenantResolver) ResolveTenant(_ context.Context, _ *model.Task) (uint, error) {
	return r.tenantID, nil
}

// buildTenantEngine 对一个租户库句柄装配完整引擎。db 由调用方保证已迁移
// （migrateTenantStores/provisioner）。
func buildTenantEngine(db *gorm.DB, tenantID uint, shared engineShared) (*tenantEngine, error) {
	taskRepo := repository.NewTaskRepository(db)
	runRepo := repository.NewRunRepository(db)
	agentExecutionRepo := repository.NewAgentExecutionRepository(db)
	artifactRepo := repository.NewArtifactRepository(db)
	auditRepo := repository.NewMergeGateAuditRepository(db)
	dependencyRepo := repository.NewDependencyRepository(db)
	writebackRepo := repository.NewWritebackRepository(db)
	effectRepo := repository.NewEffectRepository(db)
	inboundEventRepo := repository.NewInboundEventRepository(db)
	resultSubmissionRepo := repository.NewResultSubmissionRepository(db)
	stopRepo := repository.NewStopRepository(db)
	actionAdmissions := repository.NewActionAdmissionRepository(db)
	workItemLeases := repository.NewWorkItemLeaseRepository(db)
	taskRecoveryRepo := repository.NewTaskRecoveryRepository(db)

	repoStore := registeredrepo.NewStore(db)
	opts := []orchestrator.Option{
		orchestrator.WithStopRepository(stopRepo),
		orchestrator.WithActionAdmissions(actionAdmissions),
		orchestrator.WithStopRunnerResolver(func(endpoint string) (orchestrator.StopRunnerClient, error) {
			if strings.TrimSpace(endpoint) == "" {
				return nil, orchestrator.ErrStopUnavailable
			}
			return agentrunner.NewWorkspaceClient(endpoint, shared.cfg.AgentRunner.InternalToken, nil), nil
		}),
		orchestrator.WithArtifactRepository(artifactRepo),
		orchestrator.WithDependencyRepository(dependencyRepo),
		orchestrator.WithWritebackRepository(writebackRepo),
		orchestrator.WithEffectRepository(effectRepo),
		orchestrator.WithResultSubmissionRepository(resultSubmissionRepo),
		orchestrator.WithDispatchIntentSettler(agentExecutionRepo),
		orchestrator.WithDeveloperClarificationIMTarget(""),
	}

	// 组织段配置（租户库持有）驱动的三个动态消费点：IM 执行器、提醒人、
	// 接续开发白名单。全部经 Provider 读通解析，保存即热生效。
	orgConfig := orgconfig.NewProvider(db)
	opts = append(opts,
		orchestrator.WithEffectExecutor(newTenantEffectExecutor(orgConfig, shared.logger, tenantID)),
		orchestrator.WithReviewerIMMentionsProvider(tenantReviewerMentionsProvider(orgConfig, shared.logger, tenantID)),
	)
	// 平台身份按仓行解析:resolver 与写回探针按任务所属仓的 provider/base_url
	// 分派。组织段 codehost 配置仅作注册表单默认值(前端经 tenant-configuration
	// 读取注入);仓行身份显式必填,运行时不做全局回填。
	codeHostResolver := registeredrepo.NewCodeHostResolver(repoStore, nil)
	opts = append(opts,
		orchestrator.WithCodeHostBackendResolver(codeHostResolver),
		orchestrator.WithMergeRequestReaderResolver(codeHostResolver),
		orchestrator.WithWritebackAuthHandler(registeredrepo.NewWritebackAuthHandler(repoStore, nil)),
	)
	peopleService, _, err := newPeopleDirectory(db)
	if err != nil {
		return nil, fmt.Errorf("build people directory: %w", err)
	}
	opts = append(opts, orchestrator.WithAssigneeMentionDirectory(newPeopleMentionDirectory(peopleService, repoStore)))
	// 事件必须命中注册仓,任务必须绑定注册仓。写回凭据取该仓 Token。
	opts = append(opts, orchestrator.WithRepositoryLookup(repoStore))
	// Agent Runner 执行层：reviewer/developer 都经 agent-runner 派发 CLI 子进程。
	// 接入连接不再静态写死：settings.Provider 只携带默认 CLI 名、快照 revision
	// 与默认 effort，每次派发经 runnerProviderResolver 按最终 CLI（系统默认或
	// 组织覆盖）从接入槽位现解析。
	runnerSettings := orchestrator.ReviewerRunnerSettings{
		TaskTimeout: shared.cfg.AgentRunner.TaskTimeout,
		Provider: runner.ProviderConfig{
			Name:     shared.cfg.AgentRunner.Provider,
			Revision: int64(shared.cfg.AgentRunner.ProviderConfigRevision),
			Effort:   shared.cfg.AgentRunner.Effort,
		},
		ResolveRepository: runnerRepositoryResolver(repoStore),
	}
	providerResolver := runnerProviderResolver(shared.cfg.AgentRunner)
	runnerProviderLookup := func(ctx context.Context, role string) orchestrator.RunnerSelection {
		return tenantRunnerProviderLookupForRole(orgConfig, shared.logger, tenantID, role)(ctx)
	}
	opts = append(opts, orchestrator.WithRunnerDispatchPreflight(shared.dispatchRevisionGuard, runnerProviderLookup, providerResolver))
	recoveryReader := &orchestrator.RecoverySafetyReader{
		Store:            taskRecoveryRepo,
		RepositoryLookup: repoStore,
		ObjectReader:     tenantRecoveryObjectReader{repositories: repoStore, resolver: codeHostResolver},
	}
	var orch *orchestrator.Orchestrator
	orchSubmitter := orchestrator.ReviewerResultSubmitterFunc(func(ctx context.Context, request orchestrator.SubmitResultRequest) (*orchestrator.SubmitResultResponse, error) {
		return orch.SubmitResult(ctx, request)
	})
	endpointForRun := func(ctx context.Context, runID string) (string, error) {
		run, err := runRepo.GetByRunID(ctx, runID)
		if err != nil {
			return "", fmt.Errorf("resolve runner endpoint for run %s: %w", runID, err)
		}
		return strings.TrimRight(strings.TrimSpace(run.RunnerEndpoint), "/"), nil
	}
	remoteWorkspace := agentrunner.NewRoutedRemoteWorkspace(
		"", shared.cfg.AgentRunner.InternalToken, tenantID, nil, endpointForRun,
	)
	reviewerPreparer := agentrunner.NewRemoteReadOnlyPreparer(remoteWorkspace)
	developerPreparer := agentrunner.NewRemoteDeveloperPreparer(remoteWorkspace)
	deliveryFinalizer := remoteWorkspace
	opts = append(opts, orchestrator.WithRunWorkspaceCleaner(remoteWorkspace))
	opts = append(opts, orchestrator.WithArtifactRetention(artifactRetention(shared.hotSettings)))
	opts = append(opts, orchestrator.WithRepoArtifactRetentions(repoStore.ListArtifactRetentions))
	reviewerRunnerCoordinator := orchestrator.NewReviewerRunnerCoordinator(
		taskRepo, runRepo, agentExecutionRepo, reviewerPreparer, nil,
		orchSubmitter,
		orchestrator.WithRunnerCoordinatorLogger(shared.logger),
	)
	developerRunnerCoordinator := orchestrator.NewDeveloperRunnerCoordinator(
		taskRepo, runRepo, agentExecutionRepo, developerPreparer, deliveryFinalizer, nil,
		orchSubmitter,
		runnerSettings,
		orchestrator.WithRunnerCoordinatorLogger(shared.logger),
	)
	reviewerRunnerCoordinator.SetTaskBundlePublisher(remoteWorkspace)
	if shared.reviewTemplates != nil {
		reviewerRunnerCoordinator.SetReviewBundlePlanner(orchestrator.NewReviewBundlePlanner(
			shared.reviewTemplates,
			reviewtemplate.NewService(db, reviewtemplate.WithBuiltinResolver(reviewtemplate.NewBuiltinResolver())),
			runnerSettings.ResolveRepository,
			orchestrator.WithReviewBundleLogger(shared.logger),
		))
	}
	developerRunnerCoordinator.SetTaskBundlePublisher(remoteWorkspace)
	// 交付检查点(租户库):派发时钉基线,commit 与 push 之间写交付 SHA,
	// 是"提交由 Coordinator 创建"的唯一归属凭据;Agent 不可写租户库。
	deliveryCheckpoints := repository.NewDeveloperDeliveryCheckpointRepository(db)
	developerRunnerCoordinator.SetDeveloperDeliveryCheckpoints(deliveryCheckpoints)
	developerRunnerCoordinator.SetDeliveryExecutionRight(repository.NewWorkItemLeaseRepository(db))
	// 验证任务与 reviewer 共用同一只读工作区 preparer:两者都是按冻结头部
	// SHA 的只读检出,差别只在角色门禁与回传工具;tester pool 路由随核心
	// coordinator 注入(装配于 NewReady 前,构造后接入安全)。
	testerRunnerCoordinator := orchestrator.NewTesterRunnerCoordinator(
		taskRepo, runRepo, agentExecutionRepo, reviewerPreparer, nil,
		orchSubmitter,
		orchestrator.WithRunnerCoordinatorLogger(shared.logger),
	)
	testerRunnerCoordinator.SetTaskBundlePublisher(remoteWorkspace)
	intentProviderResolver := runnerIntentProviderResolver(shared.cfg.AgentRunner)
	reviewerRunnerCoordinator.SetActionAdmissions(actionAdmissions, workItemLeases, intentProviderResolver)
	developerRunnerCoordinator.SetActionAdmissions(actionAdmissions, workItemLeases, intentProviderResolver)
	testerRunnerCoordinator.SetActionAdmissions(actionAdmissions, workItemLeases, intentProviderResolver)
	opts = append(opts,
		orchestrator.WithReviewerRunner(reviewerRunnerCoordinator, runnerSettings),
		orchestrator.WithDeveloperRunner(developerRunnerCoordinator, runnerSettings),
		orchestrator.WithTesterRunner(testerRunnerCoordinator, runnerSettings),
		orchestrator.WithVerificationArtifactReader(artifactRepo),
		orchestrator.WithMergeGateAuditRepository(auditRepo),
		orchestrator.WithAutoMergeEnabled(tenantAutoMergeEnabledLookup(orgConfig, shared.logger, tenantID)),
		orchestrator.WithMergeGateClients(orchestrator.DefaultMergeGateClientFactory),
		orchestrator.WithAgentExecutionLookup(agentExecutionRepo),
		orchestrator.WithRunnerArtifactStore(remoteWorkspace),
		// 写回/合并门禁的跨实例执行权:双协调器对同一写回、同一验证任务的
		// 远端副作用必须单赢家执行(与交付执行权同库同语义)。
		orchestrator.WithWorkItemLeases(repository.NewWorkItemLeaseRepository(db)),
		orchestrator.WithTaskRecoveryRepository(taskRecoveryRepo),
		orchestrator.WithExecutionExitConfirmationRepository(repository.NewExecutionExitConfirmationRepository(db)),
		orchestrator.WithExecutionExitReader(func(endpoint string) (orchestrator.ExecutionExitReader, error) {
			if strings.TrimSpace(endpoint) == "" {
				return nil, orchestrator.ErrExecutionExitUnavailable
			}
			return agentrunner.NewAuthenticatedClient(endpoint, shared.cfg.AgentRunner.InternalToken, nil).WithLogger(shared.logger), nil
		}),
		orchestrator.WithRecoveryFactsReader(recoveryReader),
		orchestrator.WithRecoveryObjectReader(recoveryReader.ObjectReader),
		orchestrator.WithLogger(shared.logger),
	)
	// MCP 结果回传通道：签名密钥仅存内存且全引擎共享；token 声明携带本引擎
	// 租户，回传端按声明路由回同一引擎（无租户声明的 token 一律拒绝）。
	// TTL 跟随本次派发解析出的实际超时：组织放宽超时后 token 不能先于任务
	// 结束过期，轮询余量在 resultTokenTTLGrace 上叠加。
	ingressIssuer := orchestrator.RunTokenIssuerFunc(func(taskID, runID, role string, taskTimeout time.Duration) (string, error) {
		return resulttoken.Issue(shared.resultTokenSecret, resulttoken.Claims{
			TaskID: taskID, RunID: runID, Role: role, TenantID: tenantID,
			TTL: taskTimeout + resultTokenTTLGrace,
		}, time.Now())
	})
	mcpChannel := orchestrator.NewResultChannelCoordinator(
		deliveryFinalizer,
		orchSubmitter,
		runnerSettings, "mcp",
	)
	mcpChannel.SetDeveloperDeliveryCheckpoints(deliveryCheckpoints)
	// 交付执行权（run 级租约）：MCP 与文本两个通道的 commit/push 前都经它
	// 竞争同一处理权，保证跨实例只有一次可信交付。
	mcpChannel.SetDeliveryExecutionRight(repository.NewWorkItemLeaseRepository(db))
	mcpChannel.SetActionAdmissions(actionAdmissions)
	opts = append(opts, orchestrator.WithResultIngress(ingressIssuer, shared.cfg.Scheduler.TickRequest.CallbackBaseURL))
	orch = orchestrator.New(taskRepo, runRepo, opts...)
	processor := events.NewProcessor(inboundEventRepo, orch)
	processor.SetGitLabReworkLookup(tenantReworkAllowlistLookup(orgConfig, shared.logger, tenantID))
	processor.SetRepositoryLookup(repoStore)
	requirementsService := requirements.NewService(
		requirements.NewStore(db), repoStore,
		requirements.NewProviderClientFactory(nil),
	)
	// 需求发布的跨实例执行权:双协调器的 syncer 不得为同一需求各建一个
	// 远端 issue(与写回执行权同库同语义)。
	requirementsService.WithWorkItemLeases(repository.NewWorkItemLeaseRepository(db), instance.ID())
	// 租户 runner 池路由：本引擎任务恒解析为本引擎租户。
	tenantRunnerRouter := runnerpool.NewRouter(
		staticTaskTenantResolver{tenantID: tenantID},
		shared.poolSource,
		shared.runnerClientFactory,
	)
	reviewerRunnerCoordinator.SetTenantRunnerRouter(tenantRunnerRouter)
	developerRunnerCoordinator.SetTenantRunnerRouter(tenantRunnerRouter)
	testerRunnerCoordinator.SetTenantRunnerRouter(tenantRunnerRouter)
	// 组织段执行选择（CLI 与推理强度）：引擎派发时现取（保存即热生效），
	// 未配置的字段回落系统默认；推理强度按 Agent 角色取专用值，空串回落
	// 组织级通用值。
	reviewerRunnerCoordinator.SetRunnerProviderLookup(tenantRunnerProviderLookupForRole(orgConfig, shared.logger, tenantID, "ReviewerWorker"))
	developerRunnerCoordinator.SetRunnerProviderLookup(tenantRunnerProviderLookupForRole(orgConfig, shared.logger, tenantID, "DeveloperWorker"))
	testerRunnerCoordinator.SetRunnerProviderLookup(tenantRunnerProviderLookupForRole(orgConfig, shared.logger, tenantID, "TesterWorker"))
	reviewerRunnerCoordinator.SetRunnerProviderResolver(providerResolver)
	developerRunnerCoordinator.SetRunnerProviderResolver(providerResolver)
	testerRunnerCoordinator.SetRunnerProviderResolver(providerResolver)
	reviewerRunnerCoordinator.SetDispatchRevisionGuard(shared.dispatchRevisionGuard)
	developerRunnerCoordinator.SetDispatchRevisionGuard(shared.dispatchRevisionGuard)
	testerRunnerCoordinator.SetDispatchRevisionGuard(shared.dispatchRevisionGuard)
	if shared.control != nil {
		ownershipVerifier := func(ctx context.Context, endpoint string) (bool, error) {
			return shared.control.Repository().RunnerEndpointOwnedByTenant(ctx, tenantID, endpoint)
		}
		reviewerRunnerCoordinator.SetRunnerEndpointOwnershipVerifier(ownershipVerifier)
		developerRunnerCoordinator.SetRunnerEndpointOwnershipVerifier(ownershipVerifier)
		testerRunnerCoordinator.SetRunnerEndpointOwnershipVerifier(ownershipVerifier)
	}

	return &tenantEngine{
		tenantID:     tenantID,
		db:           db,
		logger:       shared.logger,
		orgConfig:    orgConfig,
		orch:         orch,
		processor:    processor,
		requirements: requirementsService,
		mcpView: handlers.MCPEngineView{
			Channel: mcpChannel, Tasks: taskRepo, Runs: runRepo,
			Rejections: repository.NewResultRejectionRepository(db),
		},
	}, nil
}

// enginePool 惰性构造并缓存各租户引擎；不存在平台引擎——tenantID=0
// 一律按不可用处理（无作用域会话、存量无租户 token 全部 fail-closed）。
// 租户全集每轮从控制面动态拉取（新建/停用组织自然生效），构造失败
// 记日志并跳过（不阻塞其他引擎）。
type enginePool struct {
	mu          sync.Mutex
	engines     map[uint]*tenantEngine
	resolver    tenantdb.UnmanagedResolver
	control     *controlplane.Service
	index       *controlplane.Repository
	shared      engineShared
	logger      *zap.Logger
	reapMu      sync.Mutex
	reapBackoff map[uint]disabledTenantReapBackoff
	now         func() time.Time
	// beforeDisabledTenantStatusCheck 在每次停用组织状态复核前触发，供生命周期
	// 测试注入并发恢复；生产为 nil。
	beforeDisabledTenantStatusCheck func(tenantID uint)
}

type disabledTenantReapBackoff struct {
	failures   int
	retryAfter time.Time
}

// newEnginePool 准备租户引擎的惰性构造；引擎随首次访问逐个建立。
func newEnginePool(resolver tenantdb.UnmanagedResolver, control *controlplane.Service, shared engineShared, logger *zap.Logger) *enginePool {
	if shared.control == nil {
		shared.control = control
	}
	return &enginePool{
		engines:     map[uint]*tenantEngine{},
		resolver:    resolver,
		control:     control,
		index:       control.Repository(),
		shared:      shared,
		logger:      logger,
		reapBackoff: map[uint]disabledTenantReapBackoff{},
		now:         time.Now,
	}
}

// forTenantID 返回该租户的引擎；0（无租户）恒为 nil——平台库没有业务
// 引擎，无作用域调用方按各自语义 fail-closed。未缓存则打开租户库并构造。
// 打开或构造失败返回 nil（调用方按场景兜底或放弃）。
//
// 句柄走 OpenUnmanaged（不参与 resolver 的 LRU 淘汰）：引擎与句柄同为
// 进程生命周期，缓存通道的淘汰 Close 会截断在用连接。
//
// 构造全程持锁：引擎构造含 schema 迁移（DDL），并发构造同一租户库会在
// sqlite 写锁上互踩（实测 16 并发构造即触发 BUSY 失败）；首建仅在缓存
// miss 时发生一次，串行化代价可接受，换来「同租户恒同一实例」的无竞态
// 保证（实例级 tickMu 单飞锁因此不分裂）。持锁做 IO 是有意取舍。
func (p *enginePool) forTenantID(ctx context.Context, tenantID uint) *tenantEngine {
	if tenantID == 0 {
		return nil
	}
	// 停用（或状态异常）租户一律无引擎：webhook/管理操作/MCP 全部落空，
	// 调用方按各自语义 fail-closed。逐调用查一次控制面（本地 sqlite），
	// 缓存命中也不例外——停用必须即时生效，不等引擎重建。
	tenant, err := p.index.GetTenant(ctx, tenantID)
	if err != nil {
		p.logger.Warn("lookup tenant for engine failed", zap.Uint("tenant_id", tenantID), zap.Error(err))
		return nil
	}
	if tenant.Status != controlplane.TenantStatusActive {
		return nil
	}
	engine, err := p.engineForTenant(tenantID)
	if err != nil {
		p.logger.Warn("prepare tenant engine failed", zap.Uint("tenant_id", tenantID), zap.Error(err))
		return nil
	}
	return engine
}

// engineForTenant 返回缓存中的租户引擎，未命中则打开租户库并构造。
// 构造或打开失败返回错误，由调用方决定降级（webhook 路径记日志跳过）
// 还是放弃（守卫路径 fail closed）。
func (p *enginePool) engineForTenant(tenantID uint) (*tenantEngine, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if engine, ok := p.engines[tenantID]; ok {
		return engine, nil
	}
	store, err := p.resolver.OpenUnmanaged(tenantID)
	if err != nil {
		return nil, fmt.Errorf("open tenant store for engine: %w", err)
	}
	engine, err := buildTenantEngine(store.DB, tenantID, p.shared)
	if err != nil {
		return nil, fmt.Errorf("build tenant engine: %w", err)
	}
	engine.store = store
	p.engines[tenantID] = engine
	return engine, nil
}

// evictTenantEngine 关闭并驱逐指定租户的缓存引擎句柄。
func (p *enginePool) evictTenantEngine(tenantID uint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	engine, ok := p.engines[tenantID]
	if !ok {
		return
	}
	if engine != nil && engine.db != nil {
		if engine.store != nil {
			_ = engine.store.Close()
		} else if sqlDB, err := engine.db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}
	delete(p.engines, tenantID)
}

// CloseTenantEngines 关闭全部租户引擎持有的独立句柄并清空缓存。
// 引擎句柄不经 resolver 缓存通道，优雅停机与测试清理需经此显式释放。
func (p *enginePool) CloseTenantEngines() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, engine := range p.engines {
		if engine == nil || engine.db == nil {
			continue
		}
		if engine.store != nil {
			_ = engine.store.Close()
		} else if sqlDB, err := engine.db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		delete(p.engines, id)
	}
}

// all 返回当前全部活跃租户引擎（租户清单动态拉取；拉取失败返回空集）。
func (p *enginePool) all(ctx context.Context) []*tenantEngine {
	result := []*tenantEngine{}
	tenants, err := p.control.ListTenants(ctx)
	if err != nil {
		p.logger.Warn("list tenants for engine sweep failed", zap.Error(err))
		return result
	}
	for _, tenant := range tenants {
		if tenant.ID == 0 || tenant.Status != controlplane.TenantStatusActive {
			continue
		}
		if engine := p.forTenantID(ctx, tenant.ID); engine != nil {
			result = append(result, engine)
		}
	}
	return result
}

// allStrict 返回全部活跃租户引擎，并把租户清单读取失败与单个租户引擎构造
// 失败上抛：系统配置保存的守卫据此 fail closed，不把枚举失败当成"没有租户"。
// tick 等尽力而为路径继续使用容错的 all。
func (p *enginePool) allStrict(ctx context.Context) ([]*tenantEngine, error) {
	tenants, err := p.control.ListTenants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	result := make([]*tenantEngine, 0, len(tenants))
	for _, tenant := range tenants {
		if tenant.ID == 0 || tenant.Status != controlplane.TenantStatusActive {
			continue
		}
		engine, err := p.engineForTenant(tenant.ID)
		if err != nil {
			return nil, fmt.Errorf("tenant %d: %w", tenant.ID, err)
		}
		result = append(result, engine)
	}
	return result, nil
}

// errTenantEngineUnavailable 表示路由索引已指认租户,但其引擎当前不可用
// (组织停用、租户库打开或构造失败)。webhook 处理器据此 fail-closed 回
// 5xx 让代码托管重试,不回落平台库。
var errTenantEngineUnavailable = errors.New("tenant engine unavailable")

// errRepoRouteMissing 表示验签通过后路由索引条目已缺失（仅剩验签与解析
// 之间条目被对账删除的微窗口）：fail-closed 回 5xx，重投后由验签按未注册
// 拒绝闭环。
var errRepoRouteMissing = errors.New("repo route missing")

// engineViewForPath 按 (provider, path) 的路由索引解析引擎视图（处理器+
// 按组织段配置构建的 Gitea/GitHub normalizer）：索引唯一行 → 该租户引擎
// 的视图；索引指认租户但引擎不可用 → 错误（fail closed，调用方 5xx 让代码
// 托管重试），故障瞬间的事件宁可被重试也不丢失。repoURL 是载荷自带完整
// 链接，仅在同路径多行命中时用于推导实例地址消歧（消歧失败同样返回
// 错误——验签层已 fail-closed，此处防御性兜底）。租户配置冷读失败同样
// 返回错误（拒收重试）。未命中同样返回错误：验签层已把未路由仓按未注册
// 401 拒收，能走到这里只剩「验签通过后条目被对账删除」的微窗口，拒收
// 重试让下一轮验签闭环。
func (p *enginePool) engineViewForPath(ctx context.Context, provider, path, repoURL string) (*handlers.WebhookEngineView, error) {
	tenantID, err := resolveTenantByPath(ctx, p.index, provider, path, repoURL)
	if err != nil {
		return nil, err
	}
	if tenantID == 0 {
		return nil, errRepoRouteMissing
	}
	engine := p.forTenantID(ctx, tenantID)
	if engine == nil {
		return nil, errTenantEngineUnavailable
	}
	return engine.tenantWebhookView(ctx)
}

// engineForSession 按请求会话的组织作用域解析引擎；无作用域会话（超管
// 直连）恒为 nil——平台库没有业务引擎，管理操作面据此 503，不回落任何
// 默认库（那会把操作写进错误的库）。租户引擎不可用同样返回 nil。
func (p *enginePool) engineForSession(c *gin.Context) *tenantEngine {
	tenantID := uint(0)
	if session := handlers.CurrentPortalSession(c); session != nil && session.EffectiveTenant != nil {
		tenantID = session.EffectiveTenant.ID
	}
	return p.forTenantID(context.Background(), tenantID)
}

// tenantEngineSweepTimeout 限制单引擎一次全租户扫描的占用：引擎内最长的
// git 交付已有 3 分钟上限（developerFinalizeTimeout），取 5 分钟既容纳合法
// 长操作，又防单个卡死引擎串行拖垮全局调度节奏。
const (
	tenantEngineSweepTimeout      = 5 * time.Minute
	disabledTenantReapBudget      = 15 * time.Second
	disabledTenantReapBackoffBase = time.Minute
	disabledTenantReapBackoffMax  = 15 * time.Minute
)

func logArtifactCleanupErrors(logger *zap.Logger, tenantID uint, results []orchestrator.ArtifactCleanupResult) bool {
	failures := 0
	firstError := ""
	for _, result := range results {
		if result.Error == "" {
			continue
		}
		failures++
		if firstError == "" {
			firstError = result.Error
		}
	}
	if failures == 0 {
		return false
	}
	if logger != nil {
		logger.Warn("tenant artifact cleanup reported errors",
			zap.Uint("tenant_id", tenantID), zap.Int("errors", failures), zap.String("first_error", firstError))
	}
	return true
}

// tickAll 串行执行各引擎的 Tick 并合并结果；单引擎失败或超预算记日志继续。
// 串行为正确性优先：各引擎内部仍有实例级单飞锁，跨引擎并发留给后续按需放开。
func (p *enginePool) tickAll(ctx context.Context, request orchestrator.TickRequest) (*orchestrator.TickResult, error) {
	merged := &orchestrator.TickResult{}
	for _, engine := range p.all(ctx) {
		engineCtx, cancel := context.WithTimeout(ctx, tenantEngineSweepTimeout)
		result, err := engine.orch.Tick(engineCtx, request)
		timedOut := errors.Is(err, context.DeadlineExceeded) || errors.Is(engineCtx.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			if errors.Is(err, orchestrator.ErrTickInProgress) {
				continue
			}
			if timedOut {
				p.logger.Warn("tenant engine tick exceeded sweep budget",
					zap.Uint("tenant_id", engine.tenantID), zap.Duration("budget", tenantEngineSweepTimeout))
				continue
			}
			p.logger.Warn("tenant engine tick failed", zap.Uint("tenant_id", engine.tenantID), zap.Error(err))
			continue
		}
		if result == nil {
			continue
		}
		logArtifactCleanupErrors(p.logger, engine.tenantID, result.CleanedArtifacts)
		merged.PolledRuns = append(merged.PolledRuns, result.PolledRuns...)
		merged.ReconciledWritebacks = append(merged.ReconciledWritebacks, result.ReconciledWritebacks...)
		merged.FinalizedResults = append(merged.FinalizedResults, result.FinalizedResults...)
		merged.Recoveries = append(merged.Recoveries, result.Recoveries...)
		merged.DispatchedTasks = append(merged.DispatchedTasks, result.DispatchedTasks...)
		merged.DispatchFailures = append(merged.DispatchFailures, result.DispatchFailures...)
		merged.ExecutedEffects = append(merged.ExecutedEffects, result.ExecutedEffects...)
		merged.GateDecisions = append(merged.GateDecisions, result.GateDecisions...)
		merged.CleanedArtifacts = append(merged.CleanedArtifacts, result.CleanedArtifacts...)
	}
	p.reapDisabledTenantRunners(ctx)
	return merged, nil
}

// reapDisabledTenantRunners 扫描仍持有 Runner 的停用组织：单轮总预算内完成
// 在途收敛与过期工作区清理，确认无残留且无报错后将 Runner 原子释放回空闲池
// 并关闭引擎句柄；失败租户按指数退避跳过后续轮次。
func (p *enginePool) reapDisabledTenantRunners(ctx context.Context) {
	reapCtx, cancel := context.WithTimeout(ctx, disabledTenantReapBudget)
	defer cancel()
	tenantIDs, err := p.control.ListDisabledTenantsWithRunners(reapCtx)
	if err != nil {
		if p.logger != nil {
			p.logger.Warn("list disabled tenants with runners failed", zap.Error(err))
		}
		return
	}
	active := make(map[uint]struct{}, len(tenantIDs))
	for _, tenantID := range tenantIDs {
		active[tenantID] = struct{}{}
	}
	p.pruneDisabledReapBackoff(active)
	for _, tenantID := range tenantIDs {
		if reapCtx.Err() != nil {
			return
		}
		if p.disabledReapRetryPending(tenantID, p.reapNow()) {
			continue
		}
		stillDisabled, statusErr := p.tenantStillDisabled(reapCtx, tenantID)
		if statusErr != nil {
			failures, delay := p.recordDisabledReapFailure(tenantID, p.reapNow())
			if p.logger != nil {
				p.logger.Warn("verify disabled tenant status failed",
					zap.Uint("tenant_id", tenantID), zap.Int("attempts", failures),
					zap.Duration("backoff", delay), zap.Error(statusErr))
			}
			continue
		}
		if !stillDisabled {
			p.clearDisabledReapBackoff(tenantID)
			continue
		}
		engine, err := p.engineForTenant(tenantID)
		if err != nil {
			failures, delay := p.recordDisabledReapFailure(tenantID, p.reapNow())
			if p.logger != nil {
				p.logger.Warn("prepare disabled tenant engine for cleanup failed",
					zap.Uint("tenant_id", tenantID), zap.Int("attempts", failures),
					zap.Duration("backoff", delay), zap.Error(err))
			}
			continue
		}
		tenantBudget := tenantEngineSweepTimeout
		if deadline, ok := reapCtx.Deadline(); ok {
			if remaining := time.Until(deadline); remaining < tenantBudget {
				tenantBudget = remaining
			}
		}
		if tenantBudget <= 0 {
			return
		}
		engineCtx, engineCancel := context.WithTimeout(reapCtx, tenantBudget)
		guard := func(checkCtx context.Context) (bool, error) {
			return p.tenantStillDisabled(checkCtx, tenantID)
		}
		results, hasResidual, cleanupErr := engine.orch.CleanupDisabledTenantArtifacts(engineCtx, guard)
		timedOut := errors.Is(cleanupErr, context.DeadlineExceeded) || errors.Is(engineCtx.Err(), context.DeadlineExceeded)
		engineCancel()
		cleanupFailed := logArtifactCleanupErrors(p.logger, tenantID, results)
		if cleanupErr != nil || cleanupFailed {
			failures, delay := p.recordDisabledReapFailure(tenantID, p.reapNow())
			if p.logger != nil {
				if timedOut {
					p.logger.Warn("disabled tenant cleanup exceeded sweep budget",
						zap.Uint("tenant_id", tenantID), zap.Duration("budget", tenantBudget),
						zap.Int("attempts", failures), zap.Duration("backoff", delay))
				} else {
					p.logger.Warn("disabled tenant cleanup failed",
						zap.Uint("tenant_id", tenantID), zap.Int("attempts", failures),
						zap.Duration("backoff", delay), zap.Error(cleanupErr))
				}
			}
			continue
		}
		if hasResidual {
			p.clearDisabledReapBackoff(tenantID)
			continue
		}
		released, err := p.control.ReleaseDisabledTenantRunners(reapCtx, tenantID)
		if err != nil {
			failures, delay := p.recordDisabledReapFailure(tenantID, p.reapNow())
			if p.logger != nil {
				p.logger.Warn("release disabled tenant runners failed",
					zap.Uint("tenant_id", tenantID), zap.Int("attempts", failures),
					zap.Duration("backoff", delay), zap.Error(err))
			}
			continue
		}
		p.clearDisabledReapBackoff(tenantID)
		if released == 0 {
			continue
		}
		if p.logger != nil {
			p.logger.Info("released runners for disabled tenant",
				zap.Uint("tenant_id", tenantID), zap.Int64("runners", released))
		}
		p.evictTenantEngine(tenantID)
	}
}

func (p *enginePool) tenantStillDisabled(ctx context.Context, tenantID uint) (bool, error) {
	if p.beforeDisabledTenantStatusCheck != nil {
		p.beforeDisabledTenantStatusCheck(tenantID)
	}
	tenant, err := p.index.GetTenant(ctx, tenantID)
	if err != nil {
		if errors.Is(err, controlplane.ErrTenantNotFound) {
			return false, nil
		}
		return false, err
	}
	return tenant.Status == controlplane.TenantStatusDisabled, nil
}

func (p *enginePool) reapNow() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func disabledTenantReapDelay(failures int) time.Duration {
	delay := disabledTenantReapBackoffBase
	for attempt := 1; attempt < failures && delay < disabledTenantReapBackoffMax; attempt++ {
		delay *= 2
	}
	if delay > disabledTenantReapBackoffMax {
		return disabledTenantReapBackoffMax
	}
	return delay
}

func (p *enginePool) disabledReapRetryPending(tenantID uint, now time.Time) bool {
	p.reapMu.Lock()
	defer p.reapMu.Unlock()
	state, ok := p.reapBackoff[tenantID]
	return ok && now.Before(state.retryAfter)
}

func (p *enginePool) recordDisabledReapFailure(tenantID uint, now time.Time) (int, time.Duration) {
	p.reapMu.Lock()
	defer p.reapMu.Unlock()
	if p.reapBackoff == nil {
		p.reapBackoff = map[uint]disabledTenantReapBackoff{}
	}
	state := p.reapBackoff[tenantID]
	state.failures++
	delay := disabledTenantReapDelay(state.failures)
	state.retryAfter = now.Add(delay)
	p.reapBackoff[tenantID] = state
	return state.failures, delay
}

func (p *enginePool) clearDisabledReapBackoff(tenantID uint) {
	p.reapMu.Lock()
	defer p.reapMu.Unlock()
	delete(p.reapBackoff, tenantID)
}

func (p *enginePool) pruneDisabledReapBackoff(active map[uint]struct{}) {
	p.reapMu.Lock()
	defer p.reapMu.Unlock()
	for tenantID := range p.reapBackoff {
		if _, ok := active[tenantID]; !ok {
			delete(p.reapBackoff, tenantID)
		}
	}
}

// requirementsSyncAll 串行同步各引擎的租户库需求；单引擎失败或超预算记
// 日志继续（预算与 tickAll 共用同一常量）。
func (p *enginePool) requirementsSyncAll(ctx context.Context) (requirements.SyncResult, error) {
	var merged requirements.SyncResult
	for _, engine := range p.all(ctx) {
		engineCtx, cancel := context.WithTimeout(ctx, tenantEngineSweepTimeout)
		result, err := engine.requirements.SyncOnce(engineCtx)
		timedOut := errors.Is(err, context.DeadlineExceeded) || errors.Is(engineCtx.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			if errors.Is(err, requirements.ErrSyncInProgress) {
				continue
			}
			if timedOut {
				p.logger.Warn("tenant requirements sync exceeded sweep budget",
					zap.Uint("tenant_id", engine.tenantID), zap.Duration("budget", tenantEngineSweepTimeout))
				continue
			}
			p.logger.Warn("tenant requirements sync failed", zap.Uint("tenant_id", engine.tenantID), zap.Error(err))
			continue
		}
		merged.Created += result.Created
		merged.Recovered += result.Recovered
		merged.Failed += result.Failed
		merged.Skipped += result.Skipped
		merged.Mirrored += result.Mirrored
		merged.MirrorErrors += result.MirrorErrors
	}
	return merged, nil
}

// MCPEngineForTenant 实现 handlers.MCPEngineSource：按 token 租户声明取
// 引擎视图；租户引擎不可用（含 tenantID=0——平台库没有业务引擎，存量
// 无租户 token 寿命早已耗尽）返回零值视图，由回传端 fail-closed（503）。
func (p *enginePool) MCPEngineForTenant(tenantID uint) handlers.MCPEngineView {
	if engine := p.forTenantID(context.Background(), tenantID); engine != nil {
		return engine.mcpView
	}
	return handlers.MCPEngineView{}
}

// OperationsFor 实现 handlers.AdminOperationEngines：按会话租户取引擎编排；
// 引擎不可用返回 nil（管理操作面 503）。
func (p *enginePool) OperationsFor(c *gin.Context) handlers.AdminOperations {
	if engine := p.engineForSession(c); engine != nil {
		return engine.orch
	}
	return nil
}

// EffectsFor 实现 handlers.AdminOperationEngines：按会话租户库建 effect 查询；
// 引擎不可用返回 nil（管理操作面 503）。
func (p *enginePool) EffectsFor(c *gin.Context) handlers.AdminEffectLookup {
	if engine := p.engineForSession(c); engine != nil {
		return admin.NewQueryService(engine.db)
	}
	return nil
}
