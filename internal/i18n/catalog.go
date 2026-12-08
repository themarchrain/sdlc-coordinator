package i18n

import "fmt"

// Key identifies a system-owned message in the embedded catalog.
type Key string

const (
	KeyCommonMessageUnavailable Key = "common.messageUnavailable"

	KeyAuthSignInRequired          Key = "auth.signInRequired"
	KeyAuthPasswordChangeRequired  Key = "auth.passwordChangeRequired"
	KeyAuthSessionRevoked          Key = "auth.sessionRevoked"
	KeyAuthSuperAdminScopeRequired Key = "auth.superAdminScopeRequired"
	KeyAuthTenantScopeRequired     Key = "auth.tenantScopeRequired"
	KeyAuthTenantDisabled          Key = "auth.tenantDisabled"
	KeyAuthAdminRoleRequired       Key = "auth.adminRoleRequired"
	KeyAuthSuperAdminRoleRequired  Key = "auth.superAdminRoleRequired"
	KeyAuthForbidden               Key = "auth.forbidden"

	KeyConfigurationGateNotReady Key = "configuration.gateNotReady"

	KeyCommonInvalidJSON        Key = "common.invalidJSON"
	KeyCommonSingleJSONObject   Key = "common.singleJSONObject"
	KeyCommonInvalidInput       Key = "common.invalidInput"
	KeyCommonResourceNotFound   Key = "common.resourceNotFound"
	KeyCommonServiceUnavailable Key = "common.serviceUnavailable"
	KeyCommonInvalidPathParam   Key = "common.invalidPathParam"
	KeyCommonPagePositive       Key = "common.pagePositive"
	KeyCommonPageSizePositive   Key = "common.pageSizePositive"
	KeyCommonPageAndSize        Key = "common.pageAndSize"
	KeyCommonRequestTooLarge8   Key = "common.requestTooLarge8"
	KeyCommonRequestTooLarge4   Key = "common.requestTooLarge4"
	KeyCommonPositiveIntNamed   Key = "common.positiveIntNamed"
	KeyCommonRFC3339Named       Key = "common.rfc3339Named"
	KeyCommonBooleanNamed       Key = "common.booleanNamed"
	KeyCommonWindowInvalid      Key = "common.windowInvalid"
	KeyCommonQueryFailed        Key = "common.queryFailed"
	KeyCommonEntityNotFound     Key = "common.entityNotFound"

	KeyEntityAutomationMetrics Key = "entity.automationMetrics"
	KeyEntityOverview          Key = "entity.overview"
	KeyEntityBusinessSummary   Key = "entity.businessSummary"
	KeyEntityTask              Key = "entity.task"
	KeyEntityRun               Key = "entity.run"
	KeyEntityArtifact          Key = "entity.artifact"
	KeyEntityDependency        Key = "entity.dependency"
	KeyEntityWriteback         Key = "entity.writeback"
	KeyEntityEffect            Key = "entity.effect"
	KeyEntityInboundEvent      Key = "entity.inboundEvent"
	KeyEntityResultSubmission  Key = "entity.resultSubmission"
	KeyEntityStopStatus        Key = "entity.stopStatus"
	KeyEntityStopPermission    Key = "entity.stopPermission"

	KeyAuthInvalidCredentials     Key = "auth.invalidCredentials"
	KeyAuthRateLimited            Key = "auth.rateLimited"
	KeyAuthPasswordChangeFirst    Key = "auth.passwordChangeFirst"
	KeyAuthPortalLoginMissing     Key = "auth.portalLoginMissing"
	KeyAuthPortalRegisterMissing  Key = "auth.portalRegisterMissing"
	KeyAuthSelectTenantMissing    Key = "auth.selectTenantMissing"
	KeyAuthChangePasswordMissing  Key = "auth.changePasswordMissing"
	KeyAuthSwitchSessionMissing   Key = "auth.switchSessionMissing"
	KeyAuthRevokeSessionsMissing  Key = "auth.revokeSessionsMissing"
	KeyAuthInviteExpiryInvalid    Key = "auth.inviteExpiryInvalid"
	KeyAuthInviteUsesInvalid      Key = "auth.inviteUsesInvalid"
	KeyAuthReasonRequired         Key = "auth.reasonRequired"
	KeyAuthCannotRemoveSelf       Key = "auth.cannotRemoveSelf"
	KeyAuthUsernameTaken          Key = "auth.usernameTaken"
	KeyAuthRunnerEndpointAssigned Key = "auth.runnerEndpointAssigned"
	KeyAuthMembershipExists       Key = "auth.membershipExists"
	KeyAuthSlugTaken              Key = "auth.slugTaken"
	KeyAuthStateConflict          Key = "auth.stateConflict"
	KeyAuthInvalidInvite          Key = "auth.invalidInvite"
	KeyAuthNoMemberships          Key = "auth.noMemberships"
	KeyAuthEnterOrganizationFirst Key = "auth.enterOrganizationFirst"
	KeyAuthInvalidTenantID        Key = "auth.invalidTenantID"

	KeySuperAdminTenantInput     Key = "superadmin.tenantInput"
	KeySuperAdminTenantName      Key = "superadmin.tenantName"
	KeySuperAdminUsername        Key = "superadmin.username"
	KeySuperAdminRunnerEndpoints Key = "superadmin.runnerEndpoints"
	KeyRepositoryNotFound        Key = "repository.notFound"

	KeyObservabilitySummaryQueryFailed Key = "observability.summaryQueryFailed"
	KeyObservabilityRecordsQueryFailed Key = "observability.recordsQueryFailed"
	KeyObservabilityRecordNotFound     Key = "observability.recordNotFound"
	KeyObservabilityDetailQueryFailed  Key = "observability.detailQueryFailed"

	KeyOperationsSchedulerUnavailable   Key = "operations.schedulerUnavailable"
	KeyOperationsEffectRetryUnavailable Key = "operations.effectRetryUnavailable"
	KeyOperationsEffectNotFound         Key = "operations.effectNotFound"
	KeyOperationsEffectQueryFailed      Key = "operations.effectQueryFailed"
	KeyOperationsEffectNotRetryable     Key = "operations.effectNotRetryable"

	KeyStopUnavailable   Key = "stop.unavailable"
	KeyStopReasonTooLong Key = "stop.reasonTooLong"
	KeyStopFailed        Key = "stop.failed"

	KeyRecoveryUnavailable              Key = "recovery.unavailable"
	KeyRecoveryExitInvalidBody          Key = "recovery.exitInvalidBody"
	KeyRecoveryExecutionStillRunning    Key = "recovery.executionStillRunning"
	KeyRecoveryExecutionStatusUnknown   Key = "recovery.executionStatusUnknown"
	KeyRecoveryExecutionExitNotRequired Key = "recovery.executionExitNotRequired"
	KeyRecoveryExecutionNotFound        Key = "recovery.executionNotFound"
	KeyRecoveryEvidenceChanged          Key = "recovery.evidenceChanged"
	KeyRecoveryTaskStale                Key = "recovery.taskStale"
	KeyRecoveryRequestConflict          Key = "recovery.requestConflict"
	KeyRecoveryConfirmInvalidBody       Key = "recovery.confirmInvalidBody"
	KeyRecoveryExitUnavailable          Key = "recovery.exitUnavailable"
	KeyRecoveryTaskNotFound             Key = "recovery.taskNotFound"
	KeyRecoveryExitFailed               Key = "recovery.exitFailed"
	KeyRecoveryCheckUnavailable         Key = "recovery.checkUnavailable"
	KeyRecoveryRequestInvalidBody       Key = "recovery.requestInvalidBody"
	KeyRecoveryNoteTooLong              Key = "recovery.noteTooLong"
	KeyRecoveryRequestConflictParams    Key = "recovery.requestConflictParams"
	KeyRecoveryNotEligible              Key = "recovery.notEligible"
	KeyRecoverySafetyBlocked            Key = "recovery.safetyBlocked"
	KeyRecoveryRiskConfirmationRequired Key = "recovery.riskConfirmationRequired"
	KeyRecoveryInvalidBody              Key = "recovery.invalidBody"
	KeyRecoveryFailed                   Key = "recovery.failed"

	KeyRepoTokenNotAttested          Key = "repository.tokenNotAttested"
	KeyRepoWebhookSecretRequired     Key = "repository.webhookSecretRequired"
	KeyRepoPlatformIdentityRequired  Key = "repository.platformIdentityRequired"
	KeyRepoInvalidPlatformIdentity   Key = "repository.invalidPlatformIdentity"
	KeyRepoTemplateMountChanged      Key = "repository.templateMountChanged"
	KeyRepoRouteIdentityClaimed      Key = "repository.routeIdentityClaimed"
	KeyRepoBusy                      Key = "repository.busy"
	KeyRepoDisableFirstForToken      Key = "repository.disableFirstForToken"
	KeyRepoDisableFirstForIdentity   Key = "repository.disableFirstForIdentity"
	KeyRepoInvalidGitIdentity        Key = "repository.invalidGitIdentity"
	KeyRepoIdentityMismatch          Key = "repository.identityMismatch"
	KeyRepoInvalid                   Key = "repository.invalid"
	KeyRepoVerifyCommandTooLong      Key = "repository.verifyCommandTooLong"
	KeyRepoTemplatesDisabledMount    Key = "repository.templatesDisabledMount"
	KeyRepoTemplatesSwitchUnreadable Key = "repository.templatesSwitchUnreadable"
	KeyRepoReviewTemplateArchived    Key = "repository.reviewTemplateArchived"
	KeyRepoReviewTemplateNotFound    Key = "repository.reviewTemplateNotFound"
	KeyRepoConflict                  Key = "repository.conflict"
	KeyRepoOperationFailed           Key = "repository.operationFailed"

	KeyRequirementNotFound           Key = "requirement.notFound"
	KeyRequirementTargetRepoNotFound Key = "requirement.targetRepoNotFound"
	KeyRequirementTargetRepoDisabled Key = "requirement.targetRepoDisabled"
	KeyRequirementInvalid            Key = "requirement.invalid"
	KeyRequirementNotEditable        Key = "requirement.notEditable"
	KeyRequirementInvalidTransition  Key = "requirement.invalidTransition"
	KeyRequirementSyncInProgress     Key = "requirement.syncInProgress"
	KeyRequirementOperationFailed    Key = "requirement.operationFailed"

	KeyTemplatesDisabled          Key = "reviewTemplates.disabled"
	KeyTemplatesSwitchUnreadable  Key = "reviewTemplates.switchUnreadable"
	KeyTemplatesSwitchUnwritable  Key = "reviewTemplates.switchUnwritable"
	KeyTemplatesEnabledRequired   Key = "reviewTemplates.enabledRequired"
	KeyTemplatesSwitchWriteFailed Key = "reviewTemplates.switchWriteFailed"
	KeyTemplateNotFound           Key = "reviewTemplates.notFound"
	KeyTemplateArchived           Key = "reviewTemplates.archived"
	KeyTemplateRevisionConflict   Key = "reviewTemplates.revisionConflict"
	KeyTemplateNameConflict       Key = "reviewTemplates.nameConflict"
	KeyTemplateBuiltinReadOnly    Key = "reviewTemplates.builtinReadOnly"
	KeyTemplatesOperationFailed   Key = "reviewTemplates.operationFailed"

	KeyPeopleGitLabLookupUnavailable  Key = "people.gitlabLookupUnavailable"
	KeyPeopleNotFound                 Key = "people.notFound"
	KeyPeopleIncompleteIdentity       Key = "people.incompleteIdentity"
	KeyPeopleInvalid                  Key = "people.invalid"
	KeyPeopleEmailConflict            Key = "people.emailConflict"
	KeyPeopleCodeHostIdentityConflict Key = "people.codeHostIdentityConflict"
	KeyPeopleGitLabTokenInvalid       Key = "people.gitlabTokenInvalid"
	KeyPeoplePlatformTokenInvalid     Key = "people.platformTokenInvalid"
	KeyPeopleGitLabUnavailable        Key = "people.gitlabUnavailable"
	KeyPeopleGiteaUnavailable         Key = "people.giteaUnavailable"
	KeyPeopleGitHubUnavailable        Key = "people.githubUnavailable"
	KeyPeopleGitLabLookupFailed       Key = "people.gitlabLookupFailed"
	KeyPeopleOperationFailed          Key = "people.operationFailed"

	KeyConnectorNotFound        Key = "connector.notFound"
	KeyConnectorDisabled        Key = "connector.disabled"
	KeyConnectorChanged         Key = "connector.changed"
	KeyConnectorTimeout         Key = "connector.timeout"
	KeyConnectorUnreachable     Key = "connector.unreachable"
	KeyConnectorOperationFailed Key = "connector.operationFailed"

	KeyConfigurationRestoreContractInvalid   Key = "configuration.restoreContractInvalid"
	KeyConfigurationRevisionConflict         Key = "configuration.revisionConflict"
	KeyConfigurationExpectedRevisionRequired Key = "configuration.expectedRevisionRequired"
	KeyConfigurationRevisionNotFound         Key = "configuration.revisionNotFound"
	KeyConfigurationRevisionSchemaExpired    Key = "configuration.revisionSchemaExpired"
	KeyConfigurationRestoreFailed            Key = "configuration.restoreFailed"
	KeyConfigurationHistoryReadFailed        Key = "configuration.historyReadFailed"
	KeyConfigurationRevisionInvalid          Key = "configuration.revisionInvalid"
	KeyConfigurationSaveFailed               Key = "configuration.saveFailed"
	KeyConfigurationRestartUnsupported       Key = "configuration.restartUnsupported"
	KeyConfigurationVersionReadFailed        Key = "configuration.versionReadFailed"
	KeyConfigurationRestartNotRequired       Key = "configuration.restartNotRequired"
	KeyConfigurationContractInvalid          Key = "configuration.contractInvalid"
	KeyTenantConfigurationReadFailed         Key = "tenantConfiguration.readFailed"
	KeyTenantCapabilityReadFailed            Key = "tenantConfiguration.capabilityReadFailed"
	KeyTenantConfigurationConflict           Key = "tenantConfiguration.conflict"
	KeyTenantConfigurationSaveFailed         Key = "tenantConfiguration.saveFailed"
	KeyTenantConfigurationContractInvalid    Key = "tenantConfiguration.contractInvalid"
	KeyTenantDataPlaneUnavailable            Key = "tenantConfiguration.dataPlaneUnavailable"

	KeySettingsUnavailable  Key = "settings.unavailable"
	KeySettingsUnknownKey   Key = "settings.unknownKey"
	KeySettingsInvalidValue Key = "settings.invalidValue"
	KeySettingsWriteFailed  Key = "settings.writeFailed"

	KeySettingsDescriptionSchedulerPaused   Key = "settings.description.schedulerPaused"
	KeySettingsDescriptionArtifactRetention Key = "settings.description.artifactRetention"

	KeyCommonListSeparator Key = "common.listSeparator"

	KeyConfigurationValidationDurationRange       Key = "configuration.validation.durationRange"
	KeyConfigurationValidationProviderInvalid     Key = "configuration.validation.providerInvalid"
	KeyConfigurationValidationConnectionFormat    Key = "configuration.validation.connectionFormat"
	KeyConfigurationValidationSlotIncomplete      Key = "configuration.validation.slotIncomplete"
	KeyConfigurationValidationCustomHeaders       Key = "configuration.validation.customHeaders"
	KeyConfigurationValidationSlotRequired        Key = "configuration.validation.slotRequired"
	KeyConfigurationValidationProviderUnsupported Key = "configuration.validation.providerUnsupported"
	KeyConfigurationValidationEffort              Key = "configuration.validation.effort"
	KeyConfigurationValidationDurationMinimum     Key = "configuration.validation.durationMinimum"
	KeyConfigurationValidationNonNegative         Key = "configuration.validation.nonNegative"
	KeyConfigurationValidationRequired            Key = "configuration.validation.required"
	KeyConfigurationValidationAbsoluteURL         Key = "configuration.validation.absoluteURL"
	KeyConfigurationValidationFailed              Key = "configuration.validation.failed"
	KeyTenantConfigurationValidationFailed        Key = "tenantConfiguration.validationFailed"
	KeyConfigurationSnapshotSchemaExpired         Key = "configuration.snapshotSchemaExpired"
	KeyConfigurationRevisionInvalidReason         Key = "configuration.revision.invalid"
	KeyConfigurationConsumerStranded              Key = "configuration.consumerStranded"
	KeyConfigurationConsumerEntry                 Key = "configuration.consumerEntry"
	KeyConfigurationActiveRunsConflict            Key = "configuration.activeRunsConflict"
	KeyConfigurationCapabilityNoResponses         Key = "configuration.capability.noResponses"
	KeyConfigurationCapabilityNoAnthropic         Key = "configuration.capability.noAnthropic"
	KeyConfigurationCapabilityNoCompleteSlot      Key = "configuration.capability.noCompleteSlot"
	KeyConfigurationCapabilityUnsupportedCLI      Key = "configuration.capability.unsupportedCLI"

	KeyTenantValidationProvider            Key = "orgconfig.validation.provider"
	KeyTenantValidationReworkUserIDs       Key = "orgconfig.validation.reworkUserIDs"
	KeyTenantValidationIMProvider          Key = "orgconfig.validation.imProvider"
	KeyTenantValidationTelegramToken       Key = "orgconfig.validation.telegramToken"
	KeyTenantValidationFeishuWebhook       Key = "orgconfig.validation.feishuWebhook"
	KeyTenantValidationMentionEmpty        Key = "orgconfig.validation.mentionEmpty"
	KeyTenantValidationEffort              Key = "orgconfig.validation.effort"
	KeyTenantValidationTaskTimeout         Key = "orgconfig.validation.taskTimeout"
	KeyTenantValidationProviderUnsupported Key = "orgconfig.validation.providerUnsupported"
)

type catalogEntry struct {
	zh string
	en string
}

var catalog = map[Key]catalogEntry{
	KeyCommonMessageUnavailable: {zh: "提示暂不可用。", en: "Message unavailable."},

	KeyAuthSignInRequired:          {zh: "请先登录", en: "Please sign in."},
	KeyAuthPasswordChangeRequired:  {zh: "首次登录请先修改密码", en: "Change your password before continuing."},
	KeyAuthSessionRevoked:          {zh: "会话已失效，请重新登录", en: "Your session has expired. Please sign in again."},
	KeyAuthSuperAdminScopeRequired: {zh: "超级管理员需通过支持访问进入组织上下文", en: "Super administrators must enter an organization through support access."},
	KeyAuthTenantScopeRequired:     {zh: "请先选择组织", en: "Select an organization first."},
	KeyAuthTenantDisabled:          {zh: "该组织已被停用", en: "This organization is disabled."},
	KeyAuthAdminRoleRequired:       {zh: "需要组织管理员权限", en: "Organization administrator permission is required."},
	KeyAuthSuperAdminRoleRequired:  {zh: "需要超级管理员权限", en: "Super administrator permission is required."},
	KeyAuthForbidden:               {zh: "没有执行该操作的权限", en: "You do not have permission to perform this action."},

	KeyConfigurationGateNotReady: {zh: "Coordinator 尚未完成运行配置，当前入口不会推进状态机", en: "The coordinator has not finished runtime configuration; this entry point will not advance the state machine."},

	KeyCommonInvalidJSON:        {zh: "请求 JSON 非法", en: "Request JSON is invalid."},
	KeyCommonSingleJSONObject:   {zh: "请求只能包含一个 JSON 对象", en: "The request must contain exactly one JSON object."},
	KeyCommonInvalidInput:       {zh: "输入不合法", en: "Invalid input."},
	KeyCommonResourceNotFound:   {zh: "资源不存在", en: "Resource not found."},
	KeyCommonServiceUnavailable: {zh: "服务暂不可用", en: "Service temporarily unavailable."},
	KeyCommonInvalidPathParam:   {zh: "路径参数不合法", en: "Invalid path parameter."},
	KeyCommonPagePositive:       {zh: "page 必须是不小于 1 的整数", en: "page must be an integer no less than 1."},
	KeyCommonPageSizePositive:   {zh: "page_size 必须是不小于 1 的整数", en: "page_size must be an integer no less than 1."},
	KeyCommonPageAndSize:        {zh: "page 和 page_size 必须是有效正整数，且 page_size 不超过 100", en: "page and page_size must be positive integers, and page_size must not exceed 100."},
	KeyCommonRequestTooLarge8:   {zh: "请求体超过 8 MiB", en: "Request body exceeds 8 MiB."},
	KeyCommonRequestTooLarge4:   {zh: "请求体超过 4 KiB", en: "Request body exceeds 4 KiB."},
	KeyCommonPositiveIntNamed:   {zh: "%s 必须是正整数", en: "%s must be a positive integer."},
	KeyCommonRFC3339Named:       {zh: "%s 必须是 RFC3339 时间", en: "%s must be an RFC3339 timestamp."},
	KeyCommonBooleanNamed:       {zh: "%s 必须是布尔值", en: "%s must be a boolean."},
	KeyCommonWindowInvalid:      {zh: "window 必须是 7d、30d 或 all", en: "window must be 7d, 30d, or all."},
	KeyCommonQueryFailed:        {zh: "查询 %s 失败", en: "Failed to query %s."},
	KeyCommonEntityNotFound:     {zh: "%s 不存在", en: "%s not found."},

	KeyEntityAutomationMetrics: {zh: "自动化指标", en: "Automation metrics"},
	KeyEntityOverview:          {zh: "Overview", en: "Overview"},
	KeyEntityBusinessSummary:   {zh: "业务结果摘要", en: "Business result summary"},
	KeyEntityTask:              {zh: "Task", en: "Task"},
	KeyEntityRun:               {zh: "Run", en: "Run"},
	KeyEntityArtifact:          {zh: "Artifact", en: "Artifact"},
	KeyEntityDependency:        {zh: "Dependency", en: "Dependency"},
	KeyEntityWriteback:         {zh: "Writeback", en: "Writeback"},
	KeyEntityEffect:            {zh: "Effect", en: "Effect"},
	KeyEntityInboundEvent:      {zh: "InboundEvent", en: "InboundEvent"},
	KeyEntityResultSubmission:  {zh: "ResultSubmission", en: "ResultSubmission"},
	KeyEntityStopStatus:        {zh: "停止状态", en: "Stop status"},
	KeyEntityStopPermission:    {zh: "停止权限", en: "Stop permission"},

	KeyAuthInvalidCredentials:     {zh: "账号或密码错误", en: "Incorrect username or password."},
	KeyAuthRateLimited:            {zh: "尝试过于频繁，请稍后再试", en: "Too many attempts. Please try again later."},
	KeyAuthPasswordChangeFirst:    {zh: "请先修改密码", en: "Change your password first."},
	KeyAuthPortalLoginMissing:     {zh: "请输入账号和密码", en: "Enter your username and password."},
	KeyAuthPortalRegisterMissing:  {zh: "请填写用户名、密码和邀请码", en: "Enter your username, password, and invitation code."},
	KeyAuthSelectTenantMissing:    {zh: "请选择组织", en: "Select an organization."},
	KeyAuthChangePasswordMissing:  {zh: "请填写当前密码和新密码", en: "Enter your current password and a new password."},
	KeyAuthSwitchSessionMissing:   {zh: "请提供要切换的会话", en: "Provide the session to switch to."},
	KeyAuthRevokeSessionsMissing:  {zh: "请提供要退出的账号列表", en: "Provide the accounts to sign out."},
	KeyAuthInviteExpiryInvalid:    {zh: "有效期须在 1-720 小时之间（留空默认 72）", en: "Validity must be between 1 and 720 hours (leave empty for the default 72)."},
	KeyAuthInviteUsesInvalid:      {zh: "次数上限须在 1-1000 之间（留空默认 10）", en: "Use limit must be between 1 and 1000 (leave empty for the default 10)."},
	KeyAuthReasonRequired:         {zh: "请填写支持访问理由", en: "Provide a reason for support access."},
	KeyAuthCannotRemoveSelf:       {zh: "不能移除自己的成员关系", en: "You cannot remove your own membership."},
	KeyAuthUsernameTaken:          {zh: "用户名已被占用", en: "Username is already taken."},
	KeyAuthRunnerEndpointAssigned: {zh: "Runner 端点已指派给其他组织", en: "Runner endpoint is already assigned to another organization."},
	KeyAuthMembershipExists:       {zh: "该成员关系已存在", en: "Membership already exists."},
	KeyAuthSlugTaken:              {zh: "组织标识已被占用", en: "Organization slug is already taken."},
	KeyAuthStateConflict:          {zh: "组织状态已处于目标状态", en: "Organization is already in the target state."},
	KeyAuthInvalidInvite:          {zh: "邀请码无效或已过期", en: "Invitation code is invalid or expired."},
	KeyAuthNoMemberships:          {zh: "账号未加入任何可用组织", en: "The account does not belong to any available organization."},
	KeyAuthEnterOrganizationFirst: {zh: "请先进入组织上下文", en: "Enter an organization context first."},
	KeyAuthInvalidTenantID:        {zh: "tenant_id 不合法", en: "tenant_id is invalid."},
	KeySuperAdminTenantInput:      {zh: "请填写组织标识和名称", en: "Enter the organization slug and name."},
	KeySuperAdminTenantName:       {zh: "请填写组织名称", en: "Enter the organization name."},
	KeySuperAdminUsername:         {zh: "请填写用户名", en: "Enter the username."},
	KeySuperAdminRunnerEndpoints:  {zh: "请提供 runner 端点列表", en: "Provide the runner endpoint list."},
	KeyRepositoryNotFound:         {zh: "仓库不存在", en: "Repository not found."},

	KeyObservabilitySummaryQueryFailed: {zh: "查询 Agent 执行摘要失败", en: "Failed to query the agent execution summary."},
	KeyObservabilityRecordsQueryFailed: {zh: "查询 Agent 执行记录失败", en: "Failed to query agent executions."},
	KeyObservabilityRecordNotFound:     {zh: "Agent 执行记录不存在", en: "Agent execution not found."},
	KeyObservabilityDetailQueryFailed:  {zh: "查询 Agent 执行详情失败", en: "Failed to query the agent execution detail."},

	KeyOperationsSchedulerUnavailable:   {zh: "Scheduler 操作不可用", en: "Scheduler operations are unavailable."},
	KeyOperationsEffectRetryUnavailable: {zh: "Effect 重试操作不可用", en: "Effect retry operations are unavailable."},
	KeyOperationsEffectNotFound:         {zh: "Effect 不存在", en: "Effect not found."},
	KeyOperationsEffectQueryFailed:      {zh: "查询 Effect 失败", en: "Failed to query effects."},
	KeyOperationsEffectNotRetryable:     {zh: "Effect 当前状态不可重试", en: "The effect cannot be retried in its current state."},

	KeyStopUnavailable:   {zh: "停止操作不可用", en: "Stop operations are unavailable."},
	KeyStopReasonTooLong: {zh: "停止原因最多 500 个字符", en: "The stop reason must not exceed 500 characters."},
	KeyStopFailed:        {zh: "停止操作失败", en: "Failed to stop the target."},

	KeyRecoveryUnavailable:              {zh: "恢复操作不可用", en: "Recovery operations are unavailable."},
	KeyRecoveryExitInvalidBody:          {zh: "request_id、execution_id、执行指纹与 recovery 说明必填，说明最多 1000 个字符", en: "request_id, execution_id, execution fingerprint, and recovery note are required; the note must not exceed 1000 characters."},
	KeyRecoveryExecutionStillRunning:    {zh: "远端执行仍在运行，不能确认退出", en: "The remote execution is still running; exit cannot be confirmed."},
	KeyRecoveryExecutionStatusUnknown:   {zh: "Runner 返回了无法识别的执行状态，不能确认退出", en: "The runner returned an unrecognized execution status; exit cannot be confirmed."},
	KeyRecoveryExecutionExitNotRequired: {zh: "该执行已有结束记录，无需确认退出", en: "This execution already has an exit record; exit confirmation is not required."},
	KeyRecoveryExecutionNotFound:        {zh: "该任务下没有这条执行记录", en: "This task has no such execution record."},
	KeyRecoveryEvidenceChanged:          {zh: "执行证据已变化，请重新读取后确认", en: "Execution evidence has changed; reload before confirming."},
	KeyRecoveryTaskStale:                {zh: "任务状态已变化，请刷新后重试", en: "The task state has changed; refresh and try again."},
	KeyRecoveryRequestConflict:          {zh: "同一请求编号已用于其他确认参数", en: "The request id is already used with different confirmation parameters."},
	KeyRecoveryConfirmInvalidBody:       {zh: "确认请求参数无效", en: "The confirmation request parameters are invalid."},
	KeyRecoveryExitUnavailable:          {zh: "执行退出确认不可用", en: "Execution exit confirmation is unavailable."},
	KeyRecoveryTaskNotFound:             {zh: "任务不存在", en: "Task not found."},
	KeyRecoveryExitFailed:               {zh: "执行退出确认失败", en: "Failed to confirm the execution exit."},
	KeyRecoveryCheckUnavailable:         {zh: "恢复安全检查暂不可用", en: "The recovery safety check is temporarily unavailable."},
	KeyRecoveryRequestInvalidBody:       {zh: "request_id 与 block_revision 必填", en: "request_id and block_revision are required."},
	KeyRecoveryNoteTooLong:              {zh: "恢复说明最多 1000 个字符", en: "The recovery note must not exceed 1000 characters."},
	KeyRecoveryRequestConflictParams:    {zh: "同一请求编号已用于其他恢复参数", en: "The request id is already used with different recovery parameters."},
	KeyRecoveryNotEligible:              {zh: "当前任务不能恢复", en: "The task cannot be recovered now."},
	KeyRecoverySafetyBlocked:            {zh: "当前任务存在未解除的安全阻塞", en: "The task has an unresolved safety blocker."},
	KeyRecoveryRiskConfirmationRequired: {zh: "未知失败原因必须确认风险并填写恢复说明", en: "An unknown failure cause requires risk confirmation and a recovery note."},
	KeyRecoveryInvalidBody:              {zh: "恢复请求参数无效", en: "The recovery request parameters are invalid."},
	KeyRecoveryFailed:                   {zh: "恢复操作失败", en: "The recovery operation failed."},

	KeyRepoTokenNotAttested:          {zh: "请确认这是 GitLab 项目级 token", en: "Confirm this is a GitLab project access token."},
	KeyRepoWebhookSecretRequired:     {zh: "请配置该仓库的 webhook secret（此仓事件验签的唯一凭据）", en: "Configure the repository webhook secret (the only credential for verifying this repository's events)."},
	KeyRepoPlatformIdentityRequired:  {zh: "请补齐该仓库的平台身份（平台与平台地址），启用前必须配置", en: "Complete the repository platform identity (platform and base URL); it is required before enabling."},
	KeyRepoInvalidPlatformIdentity:   {zh: "平台必须是 gitlab、gitea 或 github，平台地址必须是 http(s) 地址", en: "The platform must be gitlab, gitea, or github, and the base URL must be an http(s) URL."},
	KeyRepoTemplateMountChanged:      {zh: "仓库模板挂载已被其他管理员修改，请刷新后重试", en: "The repository template mount was changed by another administrator; refresh and try again."},
	KeyRepoRouteIdentityClaimed:      {zh: "该仓库身份已被其他组织注册占用；路由按先注册方归属，请联系管理员裁决", en: "This repository identity is already registered by another organization; routing belongs to the first registrant, so contact an administrator."},
	KeyRepoBusy:                      {zh: "仓库仍有活动任务，无法停用", en: "The repository still has active tasks and cannot be disabled."},
	KeyRepoDisableFirstForToken:      {zh: "请先停用仓库再更新 token 或路径", en: "Disable the repository before updating its token or path."},
	KeyRepoDisableFirstForIdentity:   {zh: "请先停用仓库再修改提交身份；身份修改不影响平台探活，保存后重新启用即可", en: "Disable the repository before changing the commit identity; the change does not affect platform liveness, so re-enable after saving."},
	KeyRepoInvalidGitIdentity:        {zh: "提交身份必须成对填写：姓名不超过 128 字符，邮箱为单个合法地址且不超过 254 字符，均不得含换行或控制字符", en: "The commit identity must be provided as a pair: the name must not exceed 128 characters, the email must be a single valid address of at most 254 characters, and neither may contain line breaks or control characters."},
	KeyRepoIdentityMismatch:          {zh: "GitLab 项目身份与已登记记录不一致", en: "The GitLab project identity does not match the registered record."},
	KeyRepoInvalid:                   {zh: "仓库配置不合法", en: "The repository configuration is invalid."},
	KeyRepoVerifyCommandTooLong:      {zh: "验证命令不能超过 512 个字符", en: "The verification command must not exceed 512 characters."},
	KeyRepoTemplatesDisabledMount:    {zh: "审查模板功能未开启，无法变更仓库挂载", en: "Review templates are disabled, so repository mounts cannot be changed."},
	KeyRepoTemplatesSwitchUnreadable: {zh: "审查模板开关暂不可读，请稍后重试", en: "The review template switch is temporarily unreadable. Please try again later."},
	KeyRepoReviewTemplateArchived:    {zh: "目标审查模板已归档，不能新增挂载", en: "The target review template is archived and cannot be mounted."},
	KeyRepoReviewTemplateNotFound:    {zh: "目标审查模板不存在", en: "The target review template does not exist."},
	KeyRepoConflict:                  {zh: "仓库路径或项目 ID 已存在", en: "The repository path or project ID already exists."},
	KeyRepoOperationFailed:           {zh: "仓库操作失败", en: "The repository operation failed."},

	KeyRequirementNotFound:           {zh: "需求不存在", en: "Requirement not found."},
	KeyRequirementTargetRepoNotFound: {zh: "目标仓库不存在", en: "The target repository does not exist."},
	KeyRequirementTargetRepoDisabled: {zh: "目标仓库未启用", en: "The target repository is not enabled."},
	KeyRequirementInvalid:            {zh: "需求标题或仓库不合法", en: "The requirement title or repository is invalid."},
	KeyRequirementNotEditable:        {zh: "当前状态不可编辑", en: "The requirement is not editable in its current state."},
	KeyRequirementInvalidTransition:  {zh: "当前状态不允许该操作", en: "The current state does not allow this operation."},
	KeyRequirementSyncInProgress:     {zh: "需求同步正在进行中", en: "Requirement synchronization is already in progress."},
	KeyRequirementOperationFailed:    {zh: "需求操作失败", en: "The requirement operation failed."},

	KeyTemplatesDisabled:          {zh: "审查模板功能未开启", en: "Review templates are disabled."},
	KeyTemplatesSwitchUnreadable:  {zh: "审查模板开关暂不可读，请稍后重试", en: "The review template switch is temporarily unreadable. Please try again later."},
	KeyTemplatesSwitchUnwritable:  {zh: "审查模板开关暂不可写", en: "The review template switch is temporarily unwritable."},
	KeyTemplatesEnabledRequired:   {zh: "enabled 必填", en: "enabled is required."},
	KeyTemplatesSwitchWriteFailed: {zh: "审查模板开关写入失败", en: "Failed to write the review template switch."},
	KeyTemplateNotFound:           {zh: "审查模板不存在", en: "Review template not found."},
	KeyTemplateArchived:           {zh: "审查模板已归档", en: "The review template is archived."},
	KeyTemplateRevisionConflict:   {zh: "模板已被其他管理员更新，请刷新后重试", en: "The template was updated by another administrator; refresh and try again."},
	KeyTemplateNameConflict:       {zh: "同名审查模板已存在", en: "A review template with this name already exists."},
	KeyTemplateBuiltinReadOnly:    {zh: "内置模板只读，请另存为租户副本", en: "Built-in templates are read-only; save a custom copy instead."},
	KeyTemplatesOperationFailed:   {zh: "审查模板操作失败", en: "The review template operation failed."},

	KeyPeopleGitLabLookupUnavailable:  {zh: "GitLab 身份查询暂不可用", en: "GitLab identity lookup is temporarily unavailable."},
	KeyPeopleNotFound:                 {zh: "人员不存在", en: "Person not found."},
	KeyPeopleIncompleteIdentity:       {zh: "启用人员前请补全 CodeHost 用户名和用户 ID", en: "Complete the CodeHost username and user ID before enabling the person."},
	KeyPeopleInvalid:                  {zh: "人员信息或查询参数不合法", en: "The person information or query parameters are invalid."},
	KeyPeopleEmailConflict:            {zh: "邮箱已被其他有效人员使用", en: "The email is already used by another active person."},
	KeyPeopleCodeHostIdentityConflict: {zh: "CodeHost 身份已被其他有效人员使用", en: "The CodeHost identity is already used by another active person."},
	KeyPeopleGitLabTokenInvalid:       {zh: "GitLab Token 无效或无查询权限", en: "The GitLab token is invalid or lacks query permission."},
	KeyPeoplePlatformTokenInvalid:     {zh: "平台 Token 无效或无查询权限", en: "The platform token is invalid or lacks query permission."},
	KeyPeopleGitLabUnavailable:        {zh: "GitLab 当前不可达或请求超时", en: "GitLab is unreachable or the request timed out."},
	KeyPeopleGiteaUnavailable:         {zh: "Gitea 当前不可达或请求超时", en: "Gitea is unreachable or the request timed out."},
	KeyPeopleGitHubUnavailable:        {zh: "GitHub 当前不可达或请求超时", en: "GitHub is unreachable or the request timed out."},
	KeyPeopleGitLabLookupFailed:       {zh: "GitLab 用户查询失败", en: "The GitLab user lookup failed."},
	KeyPeopleOperationFailed:          {zh: "人员资产操作失败", en: "The people asset operation failed."},

	KeyConnectorNotFound:        {zh: "Connector 不存在", en: "Connector not found."},
	KeyConnectorDisabled:        {zh: "Connector 已禁用", en: "The connector is disabled."},
	KeyConnectorChanged:         {zh: "Connector 配置已变化，请重新执行", en: "The connector configuration has changed; retry the operation."},
	KeyConnectorTimeout:         {zh: "Connector 请求超时", en: "The connector request timed out."},
	KeyConnectorUnreachable:     {zh: "无法连接同步器 %s", en: "Unable to reach the connector. %s"},
	KeyConnectorOperationFailed: {zh: "Connector 操作失败", en: "The connector operation failed."},

	KeyConfigurationRestoreContractInvalid:   {zh: "请求 JSON 不符合恢复契约", en: "The request JSON does not match the restore contract."},
	KeyConfigurationRevisionConflict:         {zh: "运行配置已被其他管理员更新，请刷新页面后重新提交", en: "The runtime configuration was updated by another administrator; refresh the page and submit again."},
	KeyConfigurationExpectedRevisionRequired: {zh: "请求缺少 expected_revision", en: "The request is missing expected_revision."},
	KeyConfigurationRevisionNotFound:         {zh: "指定的历史版本不存在", en: "The specified revision does not exist."},
	KeyConfigurationRevisionSchemaExpired:    {zh: "历史版本 schema 过期，无法恢复", en: "The revision schema has expired and cannot be restored."},
	KeyConfigurationRestoreFailed:            {zh: "恢复运行配置失败", en: "Failed to restore the runtime configuration."},
	KeyConfigurationHistoryReadFailed:        {zh: "读取运行配置历史失败", en: "Failed to read the runtime configuration history."},
	KeyConfigurationRevisionInvalid:          {zh: "revision 必须是非负整数", en: "revision must be a non-negative integer."},
	KeyConfigurationSaveFailed:               {zh: "保存运行配置失败", en: "Failed to save the runtime configuration."},
	KeyConfigurationRestartUnsupported:       {zh: "当前运行方式不支持应用内重启", en: "This runtime mode does not support in-app restart."},
	KeyConfigurationVersionReadFailed:        {zh: "读取运行配置版本失败", en: "Failed to read the runtime configuration version."},
	KeyConfigurationRestartNotRequired:       {zh: "当前没有等待生效的配置", en: "No configuration is waiting to take effect."},
	KeyConfigurationContractInvalid:          {zh: "请求 JSON 不符合配置契约", en: "The request JSON does not match the configuration contract."},
	KeyTenantConfigurationReadFailed:         {zh: "读取组织配置失败", en: "Failed to read the organization configuration."},
	KeyTenantCapabilityReadFailed:            {zh: "读取系统能力失败，保存被拒绝", en: "Failed to read system capabilities; the save was rejected."},
	KeyTenantConfigurationConflict:           {zh: "配置已被他人更新，请刷新后重试", en: "The configuration was updated by someone else; refresh and try again."},
	KeyTenantConfigurationSaveFailed:         {zh: "保存组织配置失败", en: "Failed to save the organization configuration."},
	KeyTenantConfigurationContractInvalid:    {zh: "请求 JSON 不符合组织配置契约", en: "The request JSON does not match the organization configuration contract."},
	KeyTenantDataPlaneUnavailable:            {zh: "租户数据面暂不可用", en: "The organization data plane is temporarily unavailable."},

	KeySettingsUnavailable:  {zh: "热设置暂不可读，请稍后重试", en: "Hot settings are unavailable. Please try again later."},
	KeySettingsUnknownKey:   {zh: "未登记的设置项", en: "Unknown setting."},
	KeySettingsInvalidValue: {zh: "设置值不合法：%s", en: "Invalid setting value: %s"},
	KeySettingsWriteFailed:  {zh: "热设置写入失败", en: "Failed to write hot settings."},

	KeySettingsDescriptionSchedulerPaused:   {zh: "暂停自动调度：暂停新任务派发、过期恢复、效果执行与产物清理；在途 run 仍会轮询、续租并在完成时落账；手动触发不受影响", en: "Automatically pause scheduling: stops new task dispatch, expiry recovery, effect execution, and artifact cleanup; in-flight runs keep polling, renewing leases, and settling on completion; manual triggers are unaffected."},
	KeySettingsDescriptionArtifactRetention: {zh: "执行产物保留时长，到期后分批清理", en: "Execution artifact retention period; expired artifacts are cleaned up in batches."},

	KeyCommonListSeparator: {zh: "；", en: "; "},

	KeyConfigurationValidationDurationRange:       {zh: "必须是 %s 到 %s 之间的有效时长", en: "Must be a valid duration between %s and %s."},
	KeyConfigurationValidationProviderInvalid:     {zh: "执行 CLI 仅支持 codex-cli、claude-cli 或 pi-cli", en: "The execution CLI must be codex-cli, claude-cli, or pi-cli."},
	KeyConfigurationValidationConnectionFormat:    {zh: "接入格式仅支持 anthropic-messages、openai-completions 或 openai-responses", en: "The connection format must be anthropic-messages, openai-completions, or openai-responses."},
	KeyConfigurationValidationSlotIncomplete:      {zh: "槽位必须同时配置 base_url、api_key 与 model", en: "The connection must configure base_url, api_key, and model together."},
	KeyConfigurationValidationCustomHeaders:       {zh: "必须是字符串键值对 JSON 对象", en: "Must be a JSON object of string key-value pairs."},
	KeyConfigurationValidationSlotRequired:        {zh: "至少需要配置一个完整的接入槽位（base_url、api_key 与 model 齐全）", en: "Configure at least one complete connection (base_url, api_key, and model)."},
	KeyConfigurationValidationProviderUnsupported: {zh: "默认执行 CLI %s 不被当前接入槽位支持", en: "The default execution CLI %s is not supported by the current connections."},
	KeyConfigurationValidationEffort:              {zh: "仅支持 low、medium、high、xhigh 或 max", en: "Use low, medium, high, xhigh, or max."},
	KeyConfigurationValidationDurationMinimum:     {zh: "必须是至少 %s 的有效时长", en: "Must be a valid duration of at least %s."},
	KeyConfigurationValidationNonNegative:         {zh: "不能小于 0", en: "Must not be less than 0."},
	KeyConfigurationValidationRequired:            {zh: "不能为空", en: "Must not be empty."},
	KeyConfigurationValidationAbsoluteURL:         {zh: "必须是完整的 http 或 https 地址", en: "Must be a complete http or https URL."},
	KeyConfigurationValidationFailed:              {zh: "运行配置校验失败", en: "Runtime configuration validation failed."},
	KeyTenantConfigurationValidationFailed:        {zh: "组织配置校验失败", en: "Organization configuration validation failed."},
	KeyConfigurationSnapshotSchemaExpired:         {zh: "历史快照 schema 过期，无法按当前结构解析", en: "The historical snapshot schema has expired and cannot be parsed with the current structure."},
	KeyConfigurationRevisionInvalidReason:         {zh: "按当前校验规则不合格：%s", en: "Fails the current validation rules: %s"},
	KeyConfigurationConsumerStranded:              {zh: "删除或更换槽位导致消费者失去依赖：%s", en: "Removing or replacing connections left consumers without their dependency: %s"},
	KeyConfigurationConsumerEntry:                 {zh: "组织 %d 的执行 CLI %s", en: "Organization %d execution CLI %s"},
	KeyConfigurationActiveRunsConflict:            {zh: "存在在途执行使用该接入槽位（%d 条）", en: "Access slot in use (active execution count: %d)."},
	KeyConfigurationCapabilityNoResponses:         {zh: "未配置 openai-responses 槽位", en: "No openai-responses connection is configured."},
	KeyConfigurationCapabilityNoAnthropic:         {zh: "未配置 anthropic-messages 槽位", en: "No anthropic-messages connection is configured."},
	KeyConfigurationCapabilityNoCompleteSlot:      {zh: "未配置任何完整的接入槽位", en: "No complete connection is configured."},
	KeyConfigurationCapabilityUnsupportedCLI:      {zh: "不支持的执行 CLI", en: "Unsupported execution CLI."},

	KeyTenantValidationProvider:            {zh: "仅支持 gitlab、gitea 或 github", en: "Use gitlab, gitea, or github."},
	KeyTenantValidationReworkUserIDs:       {zh: "用户 ID 必须为正整数字符串", en: "User IDs must be positive integer strings."},
	KeyTenantValidationIMProvider:          {zh: "IM 通知渠道仅支持 telegram 或 feishu", en: "IM notification channels must be telegram or feishu."},
	KeyTenantValidationTelegramToken:       {zh: "启用 Telegram 通知时必须填写 Bot Token", en: "A Bot Token is required when Telegram notifications are enabled."},
	KeyTenantValidationFeishuWebhook:       {zh: "启用飞书通知时必须填写群机器人 Webhook 地址", en: "A group bot webhook URL is required when Feishu notifications are enabled."},
	KeyTenantValidationMentionEmpty:        {zh: "提醒人不能为空", en: "Reviewer mentions must not be empty."},
	KeyTenantValidationEffort:              {zh: "推理强度仅支持 low、medium、high、xhigh 或 max", en: "Reasoning effort must be low, medium, high, xhigh, or max."},
	KeyTenantValidationTaskTimeout:         {zh: "必须是 1 分钟到 4 小时之间的有效时长", en: "Must be a valid duration between 1 minute and 4 hours."},
	KeyTenantValidationProviderUnsupported: {zh: "系统未配置支持 %s 的接入槽位，请先由超管在系统配置中启用对应协议", en: "No connection supports %s. Ask a super administrator to enable the matching protocol in system settings."},
}

// Text renders one catalog entry in the requested language. A missing entry
// falls back to Chinese, and an unknown key never echoes itself.
func Text(locale Locale, key Key, args ...any) string {
	template := catalogText(locale, key)
	if template == "" {
		template = catalogText(locale, KeyCommonMessageUnavailable)
	}
	if len(args) == 0 {
		return template
	}
	return fmt.Sprintf(template, args...)
}

func catalogText(locale Locale, key Key) string {
	entry, ok := catalog[key]
	if !ok {
		return ""
	}
	if locale == EN {
		if entry.en != "" {
			return entry.en
		}
		return entry.zh
	}
	if entry.zh != "" {
		return entry.zh
	}
	return entry.en
}
