import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Checkbox,
  Divider,
  Form,
  Input,
  InputNumber,
  message,
  Modal,
  Select,
  Steps,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd'
import type { FormInstance } from 'antd'

type SecretFieldName = (string | number)[]
import { CheckCircleOutlined, ReloadOutlined } from '@ant-design/icons'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { AdminApiError, adminApi } from '../api/client'
import { APP_VERSION } from '../app/version'
import type {
  ConfigurationCapabilities,
  ConfigurationRevisionPage,
  ConfigurationRevisionView,
  ConfigurationSecretChanges,
  ConfigurationSecretStatus,
  ConfigurationStatus,
  ConfigurationUpdateRequest,
  ConfigurationUpdateResult,
  ConfigurationView,
  EditableRuntimeConfiguration,
} from '../api/types'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { agentProviderLabel } from '../content/agent-providers'
import { useConfigurationStatus } from '../app/configurationStatus'
import { getLocaleSnapshot, uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'
import { ConfigurationSwitchesPanel } from './ConfigurationSwitchesPanel'
import { feedback } from '../ui/feedback'

type ConfigurationFormValues = Omit<EditableRuntimeConfiguration, 'agent_runner'> & {
  agent_runner: Omit<EditableRuntimeConfiguration['agent_runner'], 'task_timeout'> & {
    task_timeout_minutes: number
  }
  secrets: ConfigurationSecretChanges
}

type ActiveRunConflict = { run_id: string; provider: string; api: string }

const slotFormats = [
  { key: 'anthropic-messages', label: 'Anthropic Messages', hintKey: 'configuration:slotFormats.anthropicMessages' },
  { key: 'openai-completions', label: 'OpenAI Completions', hintKey: 'configuration:slotFormats.openaiCompletions' },
  { key: 'openai-responses', label: 'OpenAI Responses', hintKey: 'configuration:slotFormats.openaiResponses' },
] as const

const stepTitles = ['runtimeBoundary', 'agentRunner', 'scheduler', 'summary'] as const

export function ConfigurationPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const { sync } = useConfigurationStatus()
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [form] = Form.useForm<ConfigurationFormValues>()
  const [status, setStatus] = useState<ConfigurationStatus>()
  const [view, setView] = useState<ConfigurationView>()
  const [capabilities, setCapabilities] = useState<ConfigurationCapabilities>()
  const [capabilitiesFailed, setCapabilitiesFailed] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [step, setStep] = useState(0)
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const [conflictRuns, setConflictRuns] = useState<ActiveRunConflict[]>([])
  const [saving, setSaving] = useState(false)
  const [restarting, setRestarting] = useState(false)
  const [reviewTemplatesEnabled, setReviewTemplatesEnabled] = useState(false)
  const [switchingReviewTemplates, setSwitchingReviewTemplates] = useState(false)
  const isSetup = location.pathname === '/setup'

  useEffect(() => {
    Promise.all([adminApi.configurationStatus(), adminApi.configuration()])
      .then(([nextStatus, nextView]) => {
        setStatus(nextStatus)
        setReviewTemplatesEnabled(nextStatus.review_templates_enabled === true)
        sync(nextStatus)
        setView(nextView)
        form.setFieldsValue(toFormValues(nextView))
      })
      .catch(setError)
      .finally(() => setLoading(false))
  }, [form, sync])

  useEffect(() => {
    let active = true
    setCapabilitiesFailed(false)
    adminApi.configurationCapabilities()
      .then((next) => { if (active) setCapabilities(next) })
      .catch(() => { if (active) setCapabilitiesFailed(true) })
    return () => { active = false }
  }, [locale])

  useEffect(() => {
    setFieldErrors({})
  }, [locale])

  useEffect(() => {
    if (!restarting) return
    const timer = window.setInterval(() => {
      adminApi.configurationStatus().then((nextStatus) => {
        setStatus(nextStatus)
        // 每次轮询都回写共享层：否则边界停留在旧模式（首次初始化时是
        // setup_pending），会把重启完成后的导航弹回 /setup。
        if (nextStatus.mode === 'ready') {
          window.clearInterval(timer)
          setRestarting(false)
          feedback.message.success(uiText('configuration:save.resumed'))
          // 向导（/setup）的落地由边界接管（送首页）：navigate 走
          // transition，会输给边界的紧急重定向。/settings 重新保存时
          // 边界的 ready 重定向不触发，沿用既有落地首页。
          sync(nextStatus, { fromRestart: true })
          if (!isSetup) navigate('/', { replace: true })
        } else {
          sync(nextStatus)
        }
      }).catch(() => undefined)
    }, 1200)
    return () => window.clearInterval(timer)
  }, [isSetup, navigate, restarting, sync])

  const configuredCount = useMemo(() => view ? Object.values(view.secrets.connections ?? {}).filter((slot) => slot.api_key_configured).length : 0, [view])

  const saveAndRestart = async () => {
    if (!view) return
    const issuedLocale = getLocaleSnapshot().locale
    setSaving(true)
    setFieldErrors({})
    setConflictRuns([])
    try {
      const values = await form.validateFields()
      const request = toUpdateRequest(values, view.revision)
      const validation = await adminApi.validateConfiguration(request)
      if (!validation.valid) {
        if (getLocaleSnapshot().locale !== issuedLocale) return
        setFieldErrors(validation.field_errors)
        feedback.message.error(uiText('configuration:save.validationFailed'))
        return
      }
      const updated = await adminApi.updateConfiguration(request)
      setStatus(updated)
      sync(updated)
      setView(updated.configuration)
      await adminApi.restartConfiguration()
      setRestarting(true)
      feedback.message.success(uiText('configuration:save.saved'))
    } catch (reason) {
      if (reason instanceof AdminApiError && reason.code === 'active_runs_conflict') {
        // 409 在途冲突：列出受影响 run，保留表单内容，不自动刷新或重试。
        const details = (reason.details ?? {}) as { runs?: ActiveRunConflict[] }
        setConflictRuns(details.runs ?? [])
        feedback.message.error(uiText('configuration:save.activeRunsConflict'))
        return
      }
      if (reason instanceof AdminApiError && reason.code === 'revision_conflict') {
        feedback.message.error(uiText('configuration:save.revisionConflict'))
        return
      }
      if (reason instanceof AdminApiError && reason.code === 'validation_failed') {
        if (getLocaleSnapshot().locale === issuedLocale) {
          setFieldErrors(asFieldErrors(reason.details))
        }
        feedback.message.error(uiText('configuration:save.validationFailed'))
        return
      }
      feedback.message.error(displayRequestError(reason, 'configuration:save.failed'))
    } finally {
      setSaving(false)
    }
  }

  // 恢复成功后与手工保存走同一条重启路径：刷新状态、请求重启、进入轮询。
  const handleRestored = async (result: ConfigurationUpdateResult) => {
    setStatus(result)
    sync(result)
    setView(result.configuration)
    await adminApi.restartConfiguration()
    setRestarting(true)
    feedback.message.success(uiText('configuration:save.restored'))
  }

  if (loading) return <LoadingState />
  if (error) return <ErrorState error={error} />
  if (!status || !view) return <ErrorState error={undefined} fallbackKey="configuration:save.incomplete" />

  const stepItems = stepTitles.map((key) => ({ title: t(`configuration:steps.${key}`) }))

  const toggleReviewTemplates = async (enabled: boolean) => {
    setSwitchingReviewTemplates(true)
    try {
      const result = await adminApi.updateReviewTemplatesSwitch(enabled)
      setReviewTemplatesEnabled(result.review_templates_enabled)
      sync({ ...status, review_templates_enabled: result.review_templates_enabled })
      feedback.message.success(uiText(result.review_templates_enabled ? 'configuration:switches.reviewTemplatesEnabled' : 'configuration:switches.reviewTemplatesDisabled'))
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'configuration:switches.switchSaveFailed'))
    } finally {
      setSwitchingReviewTemplates(false)
    }
  }

  return <div className="configuration-page">
    <PageHeading
      eyebrow={isSetup ? t('configuration:heading.setupEyebrow') : t('configuration:heading.eyebrow')}
      title={isSetup ? t('configuration:heading.setupTitle') : t('configuration:heading.title')}
    />

    {status.mode === 'configuration_error' ? <Alert className="configuration-alert" type="error" showIcon message={t('configuration:alerts.configurationErrorTitle')} description={status.configuration_error || t('configuration:alerts.configurationErrorFallback')} /> : null}
    {restarting ? <Alert className="configuration-alert" type="info" showIcon icon={<ReloadOutlined spin />} message={t('configuration:alerts.restartingTitle')} description={t('configuration:alerts.restartingDescription')} /> : null}

    <section className="surface-panel configuration-shell">
      <div className="configuration-status-rail">
        <div><span>{t('configuration:statusRail.mode')}</span><Tag color={status.mode === 'ready' ? 'success' : status.mode === 'configuration_error' ? 'error' : 'processing'}>{t(`configuration:mode.${status.mode}`)}</Tag></div>
        <div><span>{t('configuration:statusRail.version')}</span><strong>{APP_VERSION}</strong></div>
        <div><span>{t('configuration:statusRail.revision')}</span><strong>{t('configuration:statusRail.revisionValue', { revision: status.revision })}</strong></div>
        <div><span>{t('configuration:statusRail.credentials')}</span><strong>{t('configuration:statusRail.credentialsValue', { configured: configuredCount })}</strong></div>
        <p>{t('configuration:statusRail.paused')}</p>
      </div>

      <div className="configuration-workbench">
        <Steps current={step} items={stepItems} size="small" responsive={false} labelPlacement="vertical" />
        <Divider />
        {conflictRuns.length > 0 ? <Alert
          className="configuration-alert"
          type="error"
          showIcon
          message={t('configuration:alerts.conflictTitle')}
          description={<ul>{conflictRuns.map((run) => <li key={run.run_id}><code>{run.run_id}</code>{t('common:labelSeparator')}{run.provider} / {run.api}</li>)}</ul>}
        /> : null}
        <Form form={form} layout="vertical" requiredMark="optional" className="configuration-form">
          <div hidden={step !== 0}><RuntimeBoundaryStep status={status} /></div>
          <div hidden={step !== 1}><AgentRunnerStep secrets={view.secrets} capabilities={capabilities} capabilitiesFailed={capabilitiesFailed} /></div>
          <div hidden={step !== 2}><RuntimeSettingsStep /></div>
          <div hidden={step !== 3}><SummaryStep form={form} fieldErrors={fieldErrors} /></div>
        </Form>

        <div className="configuration-actions">
          <Button disabled={step === 0 || saving || restarting} onClick={() => setStep((current) => current - 1)}>{t('configuration:actions.previous')}</Button>
          {step < stepItems.length - 1
            ? <Button type="primary" onClick={() => setStep((current) => current + 1)}>{t('configuration:actions.next')}</Button>
            : <Button type="primary" icon={<CheckCircleOutlined />} loading={saving || restarting} onClick={saveAndRestart}>{t('configuration:actions.saveAndRestart')}</Button>}
        </div>
      </div>
    </section>

    <ConfigurationSwitchesPanel
      reviewTemplatesEnabled={reviewTemplatesEnabled}
      switchingReviewTemplates={switchingReviewTemplates}
      onToggleReviewTemplates={(checked) => void toggleReviewTemplates(checked)}
    />

    {status.revision > 0 && view ? <ConfigurationHistoryPanel current={view} onRestored={handleRestored} /> : null}
  </div>
}

const historySourceLabels: Record<ConfigurationRevisionView['source'], string> = {
  ui: 'configuration:history.sourceUi',
  env_import: 'configuration:history.sourceEnvImport',
  restore: 'configuration:history.sourceRestore',
}

const agentRunnerDiffLabels = [
  ['service_url', 'configuration:history.fieldLabels.service_url'],
  ['provider', 'configuration:history.fieldLabels.provider'],
  ['effort', 'configuration:history.fieldLabels.effort'],
  ['task_timeout', 'configuration:history.fieldLabels.task_timeout'],
] as const

const schedulerDiffLabels = [
  ['enabled', 'configuration:history.fieldLabels.enabled'],
  ['interval', 'configuration:history.fieldLabels.interval'],
  ['callback_base_url', 'configuration:history.fieldLabels.callback_base_url'],
  ['dispatch_limit', 'configuration:history.fieldLabels.dispatch_limit'],
  ['poll_limit', 'configuration:history.fieldLabels.poll_limit'],
  ['reconciliation_limit', 'configuration:history.fieldLabels.reconciliation_limit'],
  ['finalization_limit', 'configuration:history.fieldLabels.finalization_limit'],
  ['recovery_limit', 'configuration:history.fieldLabels.recovery_limit'],
  ['effect_limit', 'configuration:history.fieldLabels.effect_limit'],
] as const

// 历史版本面板：懒加载（展开才请求），列表与 diff 一律来自服务端脱敏视图，
// 密钥只保留 configured 状态、任何界面不出现密钥值。
function ConfigurationHistoryPanel({ current, onRestored }: { current: ConfigurationView; onRestored: (result: ConfigurationUpdateResult) => void }) {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [open, setOpen] = useState(false)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [history, setHistory] = useState<ConfigurationRevisionPage>()
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historyError, setHistoryError] = useState<unknown>()
  const [blockedRevision, setBlockedRevision] = useState<ConfigurationRevisionView>()
  const [selected, setSelected] = useState<ConfigurationRevisionView>()
  const [restoring, setRestoring] = useState(false)
  const [restoreFieldErrors, setRestoreFieldErrors] = useState<Record<string, string>>({})

  const loadHistory = useCallback((nextPage: number, nextPageSize: number) => {
    setHistoryLoading(true)
    setHistoryError(undefined)
    adminApi.configurationRevisions({ page: nextPage, page_size: nextPageSize })
      .then((result) => {
        setHistory(result)
        setPage(result.page)
        setPageSize(result.page_size)
      })
      .catch(setHistoryError)
      .finally(() => setHistoryLoading(false))
  }, [])

  useEffect(() => {
    if (open) loadHistory(page, pageSize)
    // The language change refreshes localized history copy without closing the panel.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [locale])

  useEffect(() => {
    setRestoreFieldErrors({})
  }, [locale])

  useEffect(() => {
    if (!blockedRevision) return
    let active = true
    adminApi.configurationRevision(blockedRevision.revision)
      .then((detail) => { if (active) setBlockedRevision(detail) })
      .catch(() => undefined)
    return () => { active = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [locale])

  const closeDialog = () => {
    setSelected(undefined)
    setRestoreFieldErrors({})
  }

  const openBlockedReason = (record: ConfigurationRevisionView) => {
    setBlockedRevision(record)
  }

  const confirmRestore = async () => {
    if (!selected) return
    const issuedLocale = getLocaleSnapshot().locale
    setRestoring(true)
    setRestoreFieldErrors({})
    try {
      const result = await adminApi.restoreConfiguration({ revision: selected.revision, expected_revision: current.revision })
      closeDialog()
      await onRestored(result)
    } catch (reason) {
      if (reason instanceof AdminApiError && reason.code === 'revision_conflict') {
        feedback.message.error(uiText('configuration:history.revisionConflict'))
      } else if (reason instanceof AdminApiError && reason.code === 'validation_failed') {
        if (getLocaleSnapshot().locale === issuedLocale) {
          setRestoreFieldErrors(asFieldErrors(reason.details))
        }
      } else if (reason instanceof AdminApiError && reason.code === 'revision_schema_expired') {
        feedback.message.error(uiText('configuration:history.schemaExpired'))
        closeDialog()
      } else {
        feedback.message.error(displayRequestError(reason, 'configuration:history.restoreFailed'))
      }
    } finally {
      setRestoring(false)
    }
  }

  const diffRows = useMemo(
    () => selected?.config ? revisionDiffRows(current.config, selected.config, t) : [],
    [current, selected, t],
  )
  const selectedSecrets = selected?.secrets

  if (!open) {
    return <div className="surface-panel configuration-history-entry">
      <Button onClick={() => { setOpen(true); loadHistory(1, 20) }}>{t('configuration:history.entry')}</Button>
      <span>{t('configuration:history.entryDescription')}</span>
    </div>
  }

  return <section className="surface-panel configuration-history">
    <div className="configuration-inline-title">
      <div><h3>{t('configuration:history.title')}</h3></div>
      <Button onClick={() => setOpen(false)}>{t('configuration:history.collapse')}</Button>
    </div>
    {historyError ? <Alert type="error" showIcon message={t('configuration:history.loadFailed')} description={displayRequestError(historyError)} /> : null}
    <Table
      size="small"
      loading={historyLoading}
      rowKey="revision"
      dataSource={history?.revisions ?? []}
      pagination={{
        current: page,
        pageSize,
        total: history?.total ?? 0,
        showSizeChanger: false,
        onChange: loadHistory,
      }}
      columns={[
        { title: t('configuration:history.version'), dataIndex: 'revision', render: (revision: number) => `rev ${revision}` },
        { title: t('configuration:history.time'), dataIndex: 'created_at', render: (value: string) => formatDateTime(value, locale) },
        { title: t('configuration:history.source'), dataIndex: 'source', render: (source: ConfigurationRevisionView['source']) => historySourceLabels[source] ? t(historySourceLabels[source]) : source },
        {
          title: t('configuration:history.precheck'),
          dataIndex: 'restorable',
          render: (restorable: boolean, record) => {
            if (record.revision === current.revision) return <Tag>{t('configuration:history.current')}</Tag>
            return restorable
              ? <Tag color="success">{t('configuration:history.restorable')}</Tag>
              : <div className="configuration-history-blocked">
                  <Tag color="error">{t('configuration:history.unrestorable')}</Tag>
                  <Button type="link" size="small" aria-label={t('configuration:history.viewReason', { revision: record.revision })} onClick={() => openBlockedReason(record)}>{t('configuration:history.reason')}</Button>
                </div>
          },
        },
        {
          title: t('configuration:history.actions'),
          render: (_, record) => <Button size="small" disabled={!record.restorable || record.revision === current.revision} onClick={() => { setRestoreFieldErrors({}); setSelected(record) }}>{t('configuration:history.restore')}</Button>,
        },
      ]}
    />
    {blockedRevision ? <Modal
      title={t('configuration:history.reasonTitle', { revision: blockedRevision.revision })}
      open
      onCancel={() => setBlockedRevision(undefined)}
      styles={{ body: { maxHeight: '60vh', overflowY: 'auto' } }}
      footer={<Button onClick={() => setBlockedRevision(undefined)}>{t('configuration:history.close')}</Button>}
    >
      <p className="configuration-history-reason">{blockedRevision.unrestorable_reason || t('configuration:history.reasonFallback')}</p>
    </Modal> : null}
    <Modal
      title={selected ? t('configuration:history.restoreTitle', { revision: selected.revision }) : t('configuration:history.restoreFallbackTitle')}
      open={selected !== undefined}
      width={640}
      styles={{ body: { maxHeight: '60vh', overflowY: 'auto' } }}
      onCancel={closeDialog}
      footer={[
        <Button key="cancel" onClick={closeDialog}>{t('configuration:history.cancel')}</Button>,
        <Button key="confirm" type="primary" loading={restoring} onClick={confirmRestore}>{t('configuration:history.confirmRestore')}</Button>,
      ]}
    >
      <Alert
        className="configuration-alert"
        type="warning"
        showIcon
        message={t('configuration:history.warning')}
      />
      {Object.keys(restoreFieldErrors).length > 0
        ? <Alert type="error" showIcon message={t('configuration:history.rejected')} description={<ul>{Object.entries(restoreFieldErrors).map(([field, detail]) => <li key={field}><code>{field}</code>{t('common:labelSeparator')}{detail}</li>)}</ul>} />
        : null}
      {selected?.config
        ? <table className="configuration-diff">
            <thead><tr><th>{t('configuration:history.fields')}</th><th>{t('configuration:history.currentColumn')}</th><th>{t('configuration:history.selectedColumn')}</th></tr></thead>
            <tbody>
              {diffRows.length === 0
                ? <tr><td colSpan={3}>{t('configuration:history.noDiff')}</td></tr>
                : diffRows.map((row) => <tr key={row.field}><td>{row.field}</td><td>{row.current}</td><td>{row.incoming}</td></tr>)}
            </tbody>
          </table>
        : null}
      {selectedSecrets
        ? <div className="configuration-diff-secrets">
            {slotSecretKeys(current.secrets, selectedSecrets).map((slot) => (
              <div key={slot}>
                <span>{slot}</span>
                <strong>
                  API Key {current.secrets.connections?.[slot]?.api_key_configured ? t('configuration:history.secretConfigured') : t('configuration:history.secretMissing')} → {selectedSecrets.connections?.[slot]?.api_key_configured ? t('configuration:history.secretConfigured') : t('configuration:history.secretMissing')}
                  {t('common:listSeparator')}Header {current.secrets.connections?.[slot]?.custom_headers_configured ? t('configuration:history.secretConfigured') : t('configuration:history.secretMissing')} → {selectedSecrets.connections?.[slot]?.custom_headers_configured ? t('configuration:history.secretConfigured') : t('configuration:history.secretMissing')}
                </strong>
              </div>
            ))}
          </div>
        : null}
    </Modal>
  </section>
}

function revisionDiffRows(current: EditableRuntimeConfiguration, incoming: EditableRuntimeConfiguration, t: (key: string) => string) {
  const rows: Array<{ field: string; current: string; incoming: string }> = []
  const describe = (value: unknown) => typeof value === 'boolean' ? (value ? t('configuration:history.enabled') : t('configuration:history.disabled')) : String(value)
  for (const [key, labelKey] of agentRunnerDiffLabels) {
    if (current.agent_runner[key] !== incoming.agent_runner[key]) {
      rows.push({ field: t(labelKey), current: describe(current.agent_runner[key]), incoming: describe(incoming.agent_runner[key]) })
    }
  }
  for (const { key } of slotFormats) {
    const currentSlot = current.agent_runner.connections?.[key]
    const incomingSlot = incoming.agent_runner.connections?.[key]
    for (const [field, labelKey] of [['base_url', 'configuration:history.fieldLabels.base_url'], ['model', 'configuration:history.fieldLabels.model']] as const) {
      if ((currentSlot?.[field] ?? '') !== (incomingSlot?.[field] ?? '')) {
        rows.push({ field: `${key} ${t(labelKey)}`, current: describe(currentSlot?.[field] ?? ''), incoming: describe(incomingSlot?.[field] ?? '') })
      }
    }
  }
  for (const [key, labelKey] of schedulerDiffLabels) {
    if (current.scheduler[key] !== incoming.scheduler[key]) {
      rows.push({ field: t(labelKey), current: describe(current.scheduler[key]), incoming: describe(incoming.scheduler[key]) })
    }
  }
  return rows
}

function slotSecretKeys(current: ConfigurationSecretStatus, selected: ConfigurationSecretStatus) {
  return [...new Set([...Object.keys(current.connections ?? {}), ...Object.keys(selected.connections ?? {})])]
}

function asFieldErrors(details: unknown): Record<string, string> {
  if (!details || typeof details !== 'object') return {}
  const result: Record<string, string> = {}
  for (const [field, detail] of Object.entries(details as Record<string, unknown>)) {
    result[field] = String(detail)
  }
  return result
}

function RuntimeBoundaryStep({ status }: { status: ConfigurationStatus }) {
  const { t } = useTranslation()
  const initialSetup = status.mode === 'setup_pending' && status.revision === 0
  const importedLegacy = status.source === 'env_import'
  const stateTitle = initialSetup
    ? t('configuration:boundary.initialTitle')
    : status.mode === 'configuration_error'
      ? t('configuration:boundary.errorTitle')
      : importedLegacy
        ? t('configuration:boundary.importedTitle')
        : t('configuration:boundary.updateTitle')
  const stateDescription = initialSetup
    ? t('configuration:boundary.initialDescription')
    : status.mode === 'configuration_error'
      ? t('configuration:boundary.errorDescription')
      : t('configuration:boundary.updateDescription')

  return <div className="configuration-step-copy">
    <h2>{stateTitle}</h2>
    <p>{stateDescription}</p>
    {initialSetup
      ? <Alert
          className="configuration-init-status"
          type="info"
          showIcon
          message={t('configuration:boundary.initialAlertTitle')}
          description={t('configuration:boundary.initialAlertDescription')}
        />
      : <Alert
          className="configuration-init-status"
          type={status.mode === 'configuration_error' ? 'error' : 'info'}
          showIcon
          message={t('configuration:boundary.updateAlertTitle')}
          description={t('configuration:boundary.updateAlertDescription')}
        />}
    {importedLegacy ? <Alert type="success" showIcon message={t('configuration:boundary.importedAlert')} /> : null}
  </div>
}

function AgentRunnerStep({ secrets, capabilities, capabilitiesFailed }: { secrets: ConfigurationView['secrets']; capabilities?: ConfigurationCapabilities; capabilitiesFailed: boolean }) {
  const { t } = useTranslation()
  const provider = Form.useWatch(['agent_runner', 'provider']) || 'codex-cli'
  return <div>
    <Alert
      className="configuration-alert"
      type="info"
      showIcon
      message={t('configuration:agentRunner.introTitle')}
      description={t('configuration:agentRunner.introDescription')}
    />
    {capabilitiesFailed ? <Alert
      className="configuration-alert"
      type="warning"
      showIcon
      message={t('configuration:agentRunner.capabilitiesFailedTitle')}
      description={t('configuration:agentRunner.capabilitiesFailedDescription')}
    /> : null}
    <div className="configuration-form-grid">
      <Form.Item name={['agent_runner', 'service_url']} label={t('configuration:agentRunner.serviceUrlLabel')} rules={[{ required: true }, { validator: validateHTTPURL }]} extra={t('configuration:agentRunner.serviceUrlExtra')}><Input placeholder="http://agent-runner:8081" /></Form.Item>
      <Form.Item name={['agent_runner', 'provider']} label={t('configuration:agentRunner.providerLabel')} rules={[{ required: true }]} extra={t('configuration:agentRunner.providerExtra')}>
        <Select
          aria-label={t('configuration:agentRunner.providerLabel')}
          disabled={capabilitiesFailed}
          options={(capabilities?.supported_clis ?? []).map((cli) => ({ value: cli, label: cli }))}
        />
      </Form.Item>
      <div className="configuration-provider-note">{provider === 'pi-cli'
        ? t('configuration:agentRunner.piNote')
        : provider === 'claude-cli'
          ? t('configuration:agentRunner.claudeNote')
          : t('configuration:agentRunner.codexNote')}</div>
      {capabilities?.pi_protocol ? <div className="configuration-provider-note">{t('configuration:agentRunner.piProtocolPrefix')}<strong>{capabilities.pi_protocol}</strong>{t('configuration:agentRunner.piProtocolMiddle')}<strong>{capabilities.pi_model}</strong>{t('configuration:agentRunner.piProtocolSuffix')}</div> : null}
      {/* 推理强度与单任务超时已下沉组织配置（组织可选、系统兜底）；保留隐藏
          注册字段让保存 payload 原样回传加载值——后端整行替换语义下缺键会把
          系统兜底值静默清空。 */}
      <Form.Item name={['agent_runner', 'effort']} hidden><Input className="mono" /></Form.Item>
      <Form.Item name={['agent_runner', 'task_timeout_minutes']} hidden><Input className="mono" /></Form.Item>
    </div>
    <Tabs
      className="configuration-slot-tabs"
      type="card"
      tabBarGutter={8}
      defaultActiveKey={['openai-completions', 'openai-responses', 'anthropic-messages'].find((key) => secrets.connections?.[key]?.api_key_configured) ?? 'openai-responses'}
      items={slotFormats.map(({ key, label, hintKey }) => {
        const status = secrets.connections?.[key]
        return {
          key,
          forceRender: true,
          label: <span className="configuration-slot-tab" data-protocol={key}>
            <span className="configuration-slot-title">{label}</span>
            <span className="configuration-slot-status">{status?.api_key_configured ? t('configuration:agentRunner.slotConfigured') : <strong>{t('configuration:agentRunner.slotMissing')}</strong>}</span>
          </span>,
          children: <section className="configuration-slot-card" data-protocol={key}>
            <header className="configuration-slot-head"><h3>{label}</h3><p>{t(hintKey)}</p></header>
            <div className="configuration-form-grid configuration-slot-fields">
              <Form.Item name={['agent_runner', 'connections', key, 'base_url']} label={t('configuration:agentRunner.slotBaseUrl', { key })} rules={[{ validator: validateHTTPURL }]} extra={t('configuration:agentRunner.slotBaseUrlExtra')}><Input placeholder="https://llm.example.com/v1" /></Form.Item>
              <Form.Item name={['agent_runner', 'connections', key, 'model']} label={t('configuration:agentRunner.slotModel', { key })}><Input className="mono" placeholder={t('configuration:agentRunner.modelPlaceholder')} /></Form.Item>
              <SecretField name={['secrets', 'connections', key, 'api_key']} clearName={['secrets', 'connections', key, 'clear_api_key']} label={t('configuration:agentRunner.apiKey')} configured={status?.api_key_configured ?? false} />
              <SecretField name={['secrets', 'connections', key, 'custom_headers_json']} clearName={['secrets', 'connections', key, 'clear_custom_headers_json']} label={t('configuration:agentRunner.customHeaders')} configured={status?.custom_headers_configured ?? false} optional />
            </div>
          </section>,
        }
      })}
    />
    <Alert type="info" showIcon message={t('configuration:agentRunner.workspaceTitle')} description={t('configuration:agentRunner.workspaceDescription')} />
  </div>
}

function RuntimeSettingsStep() {
  const { t } = useTranslation()
  const limits = [
    ['dispatch_limit', 'configuration:runtime.dispatch'], ['poll_limit', 'configuration:runtime.poll'], ['reconciliation_limit', 'configuration:runtime.reconciliation'],
    ['finalization_limit', 'configuration:runtime.finalization'], ['recovery_limit', 'configuration:runtime.recovery'], ['effect_limit', 'configuration:runtime.effect'],
  ] as const
  return <div>
    <div className="configuration-inline-title"><div><h3>{t('configuration:runtime.scheduler')}</h3></div><Form.Item name={['scheduler', 'enabled']} valuePropName="checked"><Switch checkedChildren={t('configuration:runtime.enable')} unCheckedChildren={t('configuration:runtime.disable')} /></Form.Item></div>
    <div className="configuration-form-grid">
      <Form.Item name={['scheduler', 'interval']} label={t('configuration:runtime.interval')} rules={[{ required: true }]}><Input className="mono" placeholder="30s" /></Form.Item>
      <Form.Item name={['scheduler', 'callback_base_url']} label={t('configuration:runtime.callback')} rules={[{ required: true }, { validator: validateHTTPURL }]} extra={t('configuration:runtime.callbackExtra')}><Input className="mono" placeholder="http://sdlc-gateway:80/mcp" /></Form.Item>
    </div>
    <div className="configuration-limit-grid">{limits.map(([name, labelKey]) => <Form.Item key={name} name={['scheduler', name]} label={t('configuration:runtime.limitLabel', { label: t(labelKey) })} rules={[{ required: true }]}><InputNumber min={0} precision={0} /></Form.Item>)}</div>
  </div>
}

function SummaryStep({ form, fieldErrors }: { form: FormInstance<ConfigurationFormValues>; fieldErrors: Record<string, string> }) {
  const { t } = useTranslation()
  const values = Form.useWatch([], form) as ConfigurationFormValues | undefined
  return <div className="configuration-summary">
    <h2>{t('configuration:summary.title')}</h2>
    <p>{t('configuration:summary.description')}</p>
    <div className="configuration-summary-grid">
      <div><span>{t('configuration:summary.agentRunner')}</span><strong>{values?.agent_runner?.provider ? `${agentProviderLabel(values.agent_runner.provider)} / ${values.agent_runner.service_url}` : t('configuration:summary.notFilled')}</strong></div>
      <div><span>{t('configuration:summary.scheduler')}</span><strong>{values?.scheduler?.enabled ? t('configuration:summary.every', { interval: values.scheduler.interval }) : t('configuration:summary.disabled')}</strong></div>
    </div>
    {Object.keys(fieldErrors).length > 0 ? <Alert type="error" showIcon message={t('configuration:summary.fieldErrorsTitle')} description={<ul>{Object.entries(fieldErrors).map(([field, detail]) => <li key={field}><code>{field}</code>{t('common:labelSeparator')}{detail}</li>)}</ul> } /> : null}
  </div>
}

function SecretField({ name, clearName, label, configured, optional = false }: { name: SecretFieldName; clearName: SecretFieldName; label: string; configured: boolean; optional?: boolean }) {
  const { t } = useTranslation()
  return <div className="configuration-secret-field">
    <div className="configuration-secret-label"><span>{label}{optional ? t('configuration:secret.optional') : ''}</span>{configured ? <Tag color="success">{t('configuration:secret.configured')}</Tag> : <Tag>{t('configuration:secret.missing')}</Tag>}</div>
    <Form.Item name={name}><Input.Password autoComplete="new-password" placeholder={configured ? t('configuration:secret.keepPlaceholder') : t('configuration:secret.enterPlaceholder')} /></Form.Item>
    <Form.Item name={clearName} valuePropName="checked"><Checkbox>{t('configuration:secret.clear')}</Checkbox></Form.Item>
  </div>
}

function toFormValues(view: ConfigurationView): ConfigurationFormValues {
  const { task_timeout, ...agentRunner } = view.config.agent_runner
  return {
    ...view.config,
    agent_runner: {
      ...agentRunner,
      connections: agentRunner.connections ?? {},
      task_timeout_minutes: durationMinutes(task_timeout),
    },
    secrets: {},
  }
}

function toUpdateRequest(values: ConfigurationFormValues, expectedRevision: number): ConfigurationUpdateRequest {
  const { task_timeout_minutes, ...agentRunner } = values.agent_runner
  // 未触达的槽位密钥字段（undefined/false 占位）不进 payload：显式 set/clear
  // 之外的全部为空时保持该槽位密钥原值不变。
  const secrets: ConfigurationSecretChanges = {}
  for (const [key, changes] of Object.entries(values.secrets?.connections ?? {})) {
    const meaningful = changes.api_key !== undefined || changes.custom_headers_json !== undefined
      || changes.clear_api_key || changes.clear_custom_headers_json
    if (meaningful) {
      secrets.connections = { ...(secrets.connections ?? {}), [key]: { ...changes } }
    }
  }
  // 连接槽位以“缺席”表达删除（表单提交删除后的完整候选状态）：base_url
  // 与 model 全空且没有任何显式密钥变更的槽位不进 payload，否则空条目会被
  // 后端按“槽位出现即必须完整”拒绝，无法表达少于三个槽位的合法配置。保留
  // 有内容的条目，让真正的部分填写仍由后端 422 提示。
  const connections: EditableRuntimeConfiguration['agent_runner']['connections'] = {}
  for (const [key, slot] of Object.entries(agentRunner.connections ?? {})) {
    const hasContent = (slot.base_url ?? '').trim() !== '' || (slot.model ?? '').trim() !== ''
    const hasSecretIntent = Object.keys(secrets.connections ?? {}).includes(key)
    if (hasContent || hasSecretIntent) {
      connections[key] = slot
    }
  }
  return {
    config: {
      agent_runner: {
        ...agentRunner,
        connections,
        task_timeout: `${task_timeout_minutes}m`,
      },
      scheduler: values.scheduler,
    },
    secrets,
    expected_revision: expectedRevision,
  }
}

function durationMinutes(raw: string): number {
  const value = raw.trim()
  const match = /^(\d+(?:\.\d+)?)(ms|s|m|h)$/.exec(value)
  if (!match) return 30
  const amount = Number(match[1])
  switch (match[2]) {
    case 'ms': return Math.max(1, Math.round(amount / 60000))
    case 's': return Math.max(1, Math.round(amount / 60))
    case 'h': return Math.round(amount * 60)
    default: return Math.round(amount)
  }
}

function validateHTTPURL(_: unknown, value?: string) {
  if (!value) return Promise.resolve()
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? Promise.resolve()
      : Promise.reject(new Error(uiText('configuration:validation.httpOnly')))
  } catch {
    return Promise.reject(new Error(uiText('configuration:validation.httpFull')))
  }
}
