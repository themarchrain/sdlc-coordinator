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
import { useConfigurationStatus } from '../app/configurationStatus'

type ConfigurationFormValues = Omit<EditableRuntimeConfiguration, 'agent_runner'> & {
  agent_runner: Omit<EditableRuntimeConfiguration['agent_runner'], 'task_timeout'> & {
    task_timeout_minutes: number
  }
  secrets: ConfigurationSecretChanges
}

type ActiveRunConflict = { run_id: string; provider: string; api: string }

const slotFormats = [
  { key: 'anthropic-messages', label: 'Anthropic Messages', hint: 'claude-cli 固定使用本槽位；pi-cli 在无更高优先级槽位时回退到这里。' },
  { key: 'openai-completions', label: 'OpenAI Completions', hint: 'pi-cli 的最高优先级协议；同一网关可同时兼容多种协议并分别填入。' },
  { key: 'openai-responses', label: 'OpenAI Responses', hint: 'codex-cli 固定使用本槽位；pi-cli 的次优先协议。' },
] as const

const stepItems = [
  { title: '运行边界' },
  { title: 'Agent Runner' },
  { title: '调度' },
  { title: '保存启用' },
]

export function ConfigurationPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const { sync } = useConfigurationStatus()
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
    adminApi.configurationCapabilities()
      .then(setCapabilities)
      .catch(() => setCapabilitiesFailed(true))
  }, [form, sync])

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
          message.success('Coordinator 已按新配置恢复运行')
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
    setSaving(true)
    setFieldErrors({})
    setConflictRuns([])
    try {
      const values = await form.validateFields()
      const request = toUpdateRequest(values, view.revision)
      const validation = await adminApi.validateConfiguration(request)
      if (!validation.valid) {
        setFieldErrors(validation.field_errors)
        message.error('配置仍有未通过的字段')
        return
      }
      const updated = await adminApi.updateConfiguration(request)
      setStatus(updated)
      sync(updated)
      setView(updated.configuration)
      await adminApi.restartConfiguration()
      setRestarting(true)
      message.success('配置已保存，Coordinator 正在重启')
    } catch (reason) {
      if (reason instanceof AdminApiError && reason.code === 'active_runs_conflict') {
        // 409 在途冲突：列出受影响 run，保留表单内容，不自动刷新或重试。
        const details = (reason.details ?? {}) as { runs?: ActiveRunConflict[] }
        setConflictRuns(details.runs ?? [])
        message.error('存在在途执行使用该接入槽位，保存被拒绝')
        return
      }
      message.error(reason instanceof AdminApiError && reason.code === 'revision_conflict'
        ? '运行配置已被其他管理员更新，请刷新页面后重新提交'
        : reason instanceof Error ? reason.message : '保存配置失败')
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
    message.success('已恢复历史版本，Coordinator 正在重启')
  }

  if (loading) return <LoadingState />
  if (error) return <ErrorState error={error} />
  if (!status || !view) return <ErrorState error={new Error('配置状态不完整')} />

  const toggleReviewTemplates = async (enabled: boolean) => {
    setSwitchingReviewTemplates(true)
    try {
      const result = await adminApi.updateReviewTemplatesSwitch(enabled)
      setReviewTemplatesEnabled(result.review_templates_enabled)
      sync({ ...status, review_templates_enabled: result.review_templates_enabled })
      message.success(result.review_templates_enabled ? '审查模板已开启' : '审查模板已关闭')
    } catch (reason) {
      message.error(reason instanceof Error ? reason.message : '开关保存失败')
    } finally {
      setSwitchingReviewTemplates(false)
    }
  }

  return <div className="configuration-page">
    <PageHeading
      eyebrow={isSetup ? '首次启动' : '运行配置'}
      title={isSetup ? '初始化 Coordinator' : '系统配置'}
    />

    {status.mode === 'configuration_error' ? <Alert className="configuration-alert" type="error" showIcon message="已保存配置无法装配" description={status.configuration_error || '请修正配置并重新启用。'} /> : null}
    {restarting ? <Alert className="configuration-alert" type="info" showIcon icon={<ReloadOutlined spin />} message="服务正在重启" description="页面会持续检查服务状态。Docker 部署会自动拉起；本地 go run 需要手工重新启动。" /> : null}

    <section className="surface-panel configuration-shell">
      <div className="configuration-status-rail">
        <div><span>当前模式</span><Tag color={status.mode === 'ready' ? 'success' : status.mode === 'configuration_error' ? 'error' : 'processing'}>{modeLabel(status.mode)}</Tag></div>
        <div><span>系统版本</span><strong>{APP_VERSION}</strong></div>
        <div><span>配置版本</span><strong>rev {status.revision}</strong></div>
        <div><span>凭证状态</span><strong>{configuredCount} / 3 已配置</strong></div>
        <p>配置未完成时，Scheduler、Webhook 和 Agent Runner 均不会推进。</p>
      </div>

      <div className="configuration-workbench">
        <Steps current={step} items={stepItems} size="small" responsive={false} labelPlacement="vertical" />
        <Divider />
        {conflictRuns.length > 0 ? <Alert
          className="configuration-alert"
          type="error"
          showIcon
          message="存在在途执行使用该接入槽位"
          description={<ul>{conflictRuns.map((run) => <li key={run.run_id}><code>{run.run_id}</code>：{run.provider} / {run.api}</li>)}</ul>}
        /> : null}
        <Form form={form} layout="vertical" requiredMark="optional" className="configuration-form">
          <div hidden={step !== 0}><RuntimeBoundaryStep status={status} /></div>
          <div hidden={step !== 1}><AgentRunnerStep secrets={view.secrets} capabilities={capabilities} capabilitiesFailed={capabilitiesFailed} /></div>
          <div hidden={step !== 2}><RuntimeSettingsStep /></div>
          <div hidden={step !== 3}><SummaryStep form={form} fieldErrors={fieldErrors} /></div>
        </Form>

        <div className="configuration-actions">
          <Button disabled={step === 0 || saving || restarting} onClick={() => setStep((current) => current - 1)}>上一步</Button>
          {step < stepItems.length - 1
            ? <Button type="primary" onClick={() => setStep((current) => current + 1)}>下一步</Button>
            : <Button type="primary" icon={<CheckCircleOutlined />} loading={saving || restarting} onClick={saveAndRestart}>保存并启用</Button>}
        </div>
      </div>
    </section>

    <section className="surface-panel configuration-switch-card">
      <div className="configuration-switch-head">
        <strong>功能开关</strong>
        <Tag color="success">即时生效 · 不重启</Tag>
      </div>
      <p className="form-note configuration-switch-note">只影响功能入口和新的 Reviewer Run；已有 Run 使用自己的快照。</p>
      <div className="configuration-switch-row">
        <div>
          <strong>审查模板</strong>
          <p className="form-note">允许组织管理员管理审查模板并给仓库挂载。</p>
        </div>
        <Switch
          checked={reviewTemplatesEnabled}
          loading={switchingReviewTemplates}
          checkedChildren="开启"
          unCheckedChildren="关闭"
          aria-label="审查模板全站开关"
          onChange={(checked) => void toggleReviewTemplates(checked)}
        />
      </div>
      <p className="form-note configuration-switch-foot">写入共享控制面并记录审计；不进入运行配置 revision 历史。</p>
    </section>

    {status.revision > 0 && view ? <ConfigurationHistoryPanel current={view} onRestored={handleRestored} /> : null}
  </div>
}

const historySourceLabels: Record<ConfigurationRevisionView['source'], string> = {
  ui: '管理员保存',
  env_import: '环境导入',
  restore: '历史恢复',
}

const agentRunnerDiffLabels = [
  ['service_url', 'Runner 服务地址'],
  ['provider', '执行 Provider'],
  ['effort', '推理强度'],
  ['task_timeout', '任务超时'],
] as const

const schedulerDiffLabels = [
  ['enabled', 'Scheduler 启用'],
  ['interval', '执行间隔'],
  ['callback_base_url', '回调地址'],
  ['dispatch_limit', '派发上限'],
  ['poll_limit', '轮询上限'],
  ['reconciliation_limit', '写回对账上限'],
  ['finalization_limit', '结果完成上限'],
  ['recovery_limit', '租约恢复上限'],
  ['effect_limit', '通知执行上限'],
] as const

// 历史版本面板：懒加载（展开才请求），列表与 diff 一律来自服务端脱敏视图，
// 密钥只保留 configured 状态、任何界面不出现密钥值。
function ConfigurationHistoryPanel({ current, onRestored }: { current: ConfigurationView; onRestored: (result: ConfigurationUpdateResult) => void }) {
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

  const closeDialog = () => {
    setSelected(undefined)
    setRestoreFieldErrors({})
  }

  const confirmRestore = async () => {
    if (!selected) return
    setRestoring(true)
    setRestoreFieldErrors({})
    try {
      const result = await adminApi.restoreConfiguration({ revision: selected.revision, expected_revision: current.revision })
      closeDialog()
      await onRestored(result)
    } catch (reason) {
      if (reason instanceof AdminApiError && reason.code === 'revision_conflict') {
        message.error('运行配置已被其他管理员更新，请刷新页面后重新提交')
      } else if (reason instanceof AdminApiError && reason.code === 'validation_failed') {
        setRestoreFieldErrors(asFieldErrors(reason.details))
      } else if (reason instanceof AdminApiError && reason.code === 'revision_schema_expired') {
        message.error('历史版本 schema 过期，无法恢复')
        closeDialog()
      } else {
        message.error(reason instanceof Error ? reason.message : '恢复历史版本失败')
      }
    } finally {
      setRestoring(false)
    }
  }

  const diffRows = useMemo(
    () => selected?.config ? revisionDiffRows(current.config, selected.config) : [],
    [current, selected],
  )
  const selectedSecrets = selected?.secrets

  if (!open) {
    return <div className="surface-panel configuration-history-entry">
      <Button onClick={() => { setOpen(true); loadHistory(1, 20) }}>历史版本</Button>
      <span>从不可变的配置历史中挑选一版恢复。</span>
    </div>
  }

  return <section className="surface-panel configuration-history">
    <div className="configuration-inline-title">
      <div><h3>历史版本</h3></div>
      <Button onClick={() => setOpen(false)}>收起</Button>
    </div>
    {historyError ? <Alert type="error" showIcon message="历史版本读取失败" description={historyError instanceof Error ? historyError.message : undefined} /> : null}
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
        { title: '版本', dataIndex: 'revision', render: (revision: number) => `rev ${revision}` },
        { title: '时间', dataIndex: 'created_at', render: (value: string) => formatTime(value) },
        { title: '来源', dataIndex: 'source', render: (source: ConfigurationRevisionView['source']) => historySourceLabels[source] ?? source },
        {
          title: '恢复预检',
          dataIndex: 'restorable',
          render: (restorable: boolean, record) => {
            if (record.revision === current.revision) return <Tag>当前版本</Tag>
            return restorable
              ? <Tag color="success">可恢复</Tag>
              : <div className="configuration-history-blocked">
                  <Tag color="error">不可恢复</Tag>
                  <Button type="link" size="small" aria-label={`查看 rev ${record.revision} 不可恢复原因`} onClick={() => setBlockedRevision(record)}>查看原因</Button>
                </div>
          },
        },
        {
          title: '操作',
          render: (_, record) => <Button size="small" disabled={!record.restorable || record.revision === current.revision} onClick={() => { setRestoreFieldErrors({}); setSelected(record) }}>恢复</Button>,
        },
      ]}
    />
    {blockedRevision ? <Modal
      title={`rev ${blockedRevision.revision} 不可恢复原因`}
      open
      onCancel={() => setBlockedRevision(undefined)}
      styles={{ body: { maxHeight: '60vh', overflowY: 'auto' } }}
      footer={<Button onClick={() => setBlockedRevision(undefined)}>关闭</Button>}
    >
      <p className="configuration-history-reason">{blockedRevision.unrestorable_reason || '未通过当前恢复预检。'}</p>
    </Modal> : null}
    <Modal
      title={selected ? `恢复 rev ${selected.revision}` : '恢复历史版本'}
      open={selected !== undefined}
      width={640}
      styles={{ body: { maxHeight: '60vh', overflowY: 'auto' } }}
      onCancel={closeDialog}
      footer={[
        <Button key="cancel" onClick={closeDialog}>取消</Button>,
        <Button key="confirm" type="primary" loading={restoring} onClick={confirmRestore}>确认恢复</Button>,
      ]}
    >
      <Alert
        className="configuration-alert"
        type="warning"
        showIcon
        message="恢复会以所选历史版本为候选追加一版新配置，并按现行流程重启后生效；历史记录本身不会被改写。API Key 与自定义 Header 会一并恢复为该历史版本的值（页面不显示明文），该版本未配置的密钥会被清空。"
      />
      {Object.keys(restoreFieldErrors).length > 0
        ? <Alert type="error" showIcon message="恢复被拒绝：所选版本未通过当前校验规则" description={<ul>{Object.entries(restoreFieldErrors).map(([field, detail]) => <li key={field}><code>{field}</code>：{detail}</li>)}</ul>} />
        : null}
      {selected?.config
        ? <table className="configuration-diff">
            <thead><tr><th>字段</th><th>当前</th><th>所选</th></tr></thead>
            <tbody>
              {diffRows.length === 0
                ? <tr><td colSpan={3}>所选版本与当前配置的非密钥字段一致</td></tr>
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
                  API Key {current.secrets.connections?.[slot]?.api_key_configured ? '已配置' : '未配置'} → {selectedSecrets.connections?.[slot]?.api_key_configured ? '已配置' : '未配置'}
                  ；Header {current.secrets.connections?.[slot]?.custom_headers_configured ? '已配置' : '未配置'} → {selectedSecrets.connections?.[slot]?.custom_headers_configured ? '已配置' : '未配置'}
                </strong>
              </div>
            ))}
          </div>
        : null}
    </Modal>
  </section>
}

function revisionDiffRows(current: EditableRuntimeConfiguration, incoming: EditableRuntimeConfiguration) {
  const rows: Array<{ field: string; current: string; incoming: string }> = []
  const describe = (value: unknown) => typeof value === 'boolean' ? (value ? '启用' : '停用') : String(value)
  for (const [key, label] of agentRunnerDiffLabels) {
    if (current.agent_runner[key] !== incoming.agent_runner[key]) {
      rows.push({ field: label, current: describe(current.agent_runner[key]), incoming: describe(incoming.agent_runner[key]) })
    }
  }
  for (const { key } of slotFormats) {
    const currentSlot = current.agent_runner.connections?.[key]
    const incomingSlot = incoming.agent_runner.connections?.[key]
    for (const [field, label] of [['base_url', '接入地址'], ['model', '执行模型']] as const) {
      if ((currentSlot?.[field] ?? '') !== (incomingSlot?.[field] ?? '')) {
        rows.push({ field: `${key} ${label}`, current: describe(currentSlot?.[field] ?? ''), incoming: describe(incomingSlot?.[field] ?? '') })
      }
    }
  }
  for (const [key, label] of schedulerDiffLabels) {
    if (current.scheduler[key] !== incoming.scheduler[key]) {
      rows.push({ field: label, current: describe(current.scheduler[key]), incoming: describe(incoming.scheduler[key]) })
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

function formatTime(value: string) {
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString()
}

function RuntimeBoundaryStep({ status }: { status: ConfigurationStatus }) {
  const initialSetup = status.mode === 'setup_pending' && status.revision === 0
  const importedLegacy = status.source === 'env_import'
  const stateTitle = initialSetup
    ? '当前尚未完成初始化'
    : status.mode === 'configuration_error'
      ? '当前配置未能正常启动'
      : importedLegacy
        ? '已导入旧配置，等待你确认'
        : '准备更新当前运行配置'
  const stateDescription = initialSetup
    ? '自动化能力尚未启动。完成本向导并保存后，Coordinator 才会开始按你的配置运行。'
    : status.mode === 'configuration_error'
      ? '请检查并修正下面的配置，然后重新保存启用。'
      : '已有配置和历史数据会保留；最后保存时会以本次填写内容作为新的完整运行配置。'

  return <div className="configuration-step-copy">
    <h2>{stateTitle}</h2>
    <p>{stateDescription}</p>
    {initialSetup
      ? <Alert
          className="configuration-init-status"
          type="info"
          showIcon
          message="系统尚未初始化，请完成以下配置后启用。"
          description="请依次完成 Agent Runner 和调度设置。最后一步点击“保存并启用”后，系统会保存完整配置并自动重启；重启完成后自动化能力才会开始运行。组织级配置（代码仓库默认值、通知）由组织管理员在组织工作台维护。"
        />
      : <Alert
          className="configuration-init-status"
          type={status.mode === 'configuration_error' ? 'error' : 'info'}
          showIcon
          message="系统已初始化，点击“下一步”开始更新配置，手动确认后，将重启并应用。"
          description="请依次完成 Agent Runner 和调度设置。最后一步点击“保存并启用”后，系统会用本次填写的完整配置覆盖当前运行配置，并自动重启；重启完成后新配置才会生效。组织级配置（代码仓库默认值、通知）由组织管理员在组织工作台维护。"
        />}
    {importedLegacy ? <Alert type="success" showIcon message="旧环境变量已完成一次性导入；请确认后保存，后续以数据库中的运行配置为准。" /> : null}
  </div>
}

function AgentRunnerStep({ secrets, capabilities, capabilitiesFailed }: { secrets: ConfigurationView['secrets']; capabilities?: ConfigurationCapabilities; capabilitiesFailed: boolean }) {
  const provider = Form.useWatch(['agent_runner', 'provider']) || 'codex-cli'
  return <div>
    <Alert
      className="configuration-alert"
      type="info"
      showIcon
      message="Reviewer 与 Developer 通过独立 Runner 执行"
      description="Coordinator 通过 HTTP 调用 Runner，仓库准备、执行和交付由 Runner 完成。这里填写 Coordinator 可访问的默认 Runner 地址；接入信息按 API 格式分成三个槽位，各槽位独立持有 base URL、API Key 与模型。"
    />
    {capabilitiesFailed ? <Alert
      className="configuration-alert"
      type="warning"
      showIcon
      message="系统能力加载失败"
      description="无法读取当前槽位支持的 CLI 列表，默认执行 CLI 暂不可修改；请刷新页面后重试。"
    /> : null}
    <div className="configuration-form-grid">
      <Form.Item name={['agent_runner', 'service_url']} label="Runner 服务地址" rules={[{ required: true }, { validator: validateHTTPURL }]} extra="使用可达的服务名和端口，例如 http://agent-runner:8081。该地址是默认端点，不是多个 Runner 的地址列表。"><Input placeholder="http://agent-runner:8081" /></Form.Item>
      <Form.Item name={['agent_runner', 'provider']} label="默认执行 CLI" rules={[{ required: true }]} extra="只能选择当前接入槽位支持的 CLI；组织端仅能在系统已支持的范围内选择。">
        <Select
          aria-label="默认执行 CLI"
          disabled={capabilitiesFailed}
          options={(capabilities?.supported_clis ?? []).map((cli) => ({ value: cli, label: cli }))}
        />
      </Form.Item>
      <div className="configuration-provider-note">{provider === 'pi-cli'
        ? '裸 Agent，不加载个人 Pi 配置、MCP、skills 或历史会话。协议按槽位优先级自动派生（Completions 优先），见下方只读提示。'
        : provider === 'claude-cli'
          ? '裸 Agent，不加载个人 Claude Code 配置、MCP、skills 或历史会话。要求 anthropic-messages 槽位配置完整。'
          : '裸 Agent，不加载个人 Codex 配置、MCP、skills 或历史会话。要求 openai-responses 槽位配置完整。'}</div>
      {capabilities?.pi_protocol ? <div className="configuration-provider-note">pi 生效协议：<strong>{capabilities.pi_protocol}</strong>，模型 <strong>{capabilities.pi_model}</strong>（按槽位优先级派生，只读）</div> : null}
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
      items={slotFormats.map(({ key, label, hint }) => {
        const status = secrets.connections?.[key]
        return {
          key,
          forceRender: true,
          label: <span className="configuration-slot-tab" data-protocol={key}>
            <span className="configuration-slot-title">{label}</span>
            <span className="configuration-slot-status">{status?.api_key_configured ? '已配置' : <strong>未配置</strong>}</span>
          </span>,
          children: <section className="configuration-slot-card" data-protocol={key}>
            <header className="configuration-slot-head"><h3>{label}</h3><p>{hint}</p></header>
            <div className="configuration-form-grid configuration-slot-fields">
              <Form.Item name={['agent_runner', 'connections', key, 'base_url']} label={`${key} 接入地址`} rules={[{ validator: validateHTTPURL }]} extra="槽位完整要求 base URL、API Key 与模型同时填写。"><Input placeholder="https://llm.example.com/v1" /></Form.Item>
              <Form.Item name={['agent_runner', 'connections', key, 'model']} label={`${key} 模型`}><Input className="mono" placeholder="模型 ID" /></Form.Item>
              <SecretField name={['secrets', 'connections', key, 'api_key']} clearName={['secrets', 'connections', key, 'clear_api_key']} label="API Key" configured={status?.api_key_configured ?? false} />
              <SecretField name={['secrets', 'connections', key, 'custom_headers_json']} clearName={['secrets', 'connections', key, 'clear_custom_headers_json']} label="自定义 Header JSON" configured={status?.custom_headers_configured ?? false} optional />
            </div>
          </section>,
        }
      })}
    />
    <Alert type="info" showIcon message="工作区由 Runner 部署配置管理" description="Runner 通过 AGENT_RUNNER_WORKSPACE_ROOT 和目录挂载管理实际工作目录。修改目录需要调整部署配置并重新创建 Runner 容器。Coordinator 通过 HTTP 操作 Runner 工作区，无需挂载该目录，多个 Runner 各自保存文件。" />
  </div>
}

function RuntimeSettingsStep() {
  const limits = [
    ['dispatch_limit', '派发'], ['poll_limit', '轮询'], ['reconciliation_limit', '写回对账'],
    ['finalization_limit', '结果完成'], ['recovery_limit', '租约恢复'], ['effect_limit', '通知执行'],
  ] as const
  return <div>
    <div className="configuration-inline-title"><div><h3>Scheduler</h3></div><Form.Item name={['scheduler', 'enabled']} valuePropName="checked"><Switch checkedChildren="启用" unCheckedChildren="停用" /></Form.Item></div>
    <div className="configuration-form-grid">
      <Form.Item name={['scheduler', 'interval']} label="执行间隔" rules={[{ required: true }]}><Input className="mono" placeholder="30s" /></Form.Item>
      <Form.Item name={['scheduler', 'callback_base_url']} label="MCP 结果回调地址" rules={[{ required: true }, { validator: validateHTTPURL }]} extra="填写 Runner 内 Agent 可访问的完整 MCP 地址，包含 /mcp，例如 http://sdlc-gateway:80/mcp。GitHub 等平台的 Webhook 接收地址独立配置。"><Input className="mono" placeholder="http://sdlc-gateway:80/mcp" /></Form.Item>
    </div>
    <div className="configuration-limit-grid">{limits.map(([name, label]) => <Form.Item key={name} name={['scheduler', name]} label={`${label}上限`} rules={[{ required: true }]}><InputNumber min={0} precision={0} /></Form.Item>)}</div>
  </div>
}

function SummaryStep({ form, fieldErrors }: { form: FormInstance<ConfigurationFormValues>; fieldErrors: Record<string, string> }) {
  const values = Form.useWatch([], form) as ConfigurationFormValues | undefined
  return <div className="configuration-summary">
    <h2>保存完整配置并重启</h2>
    <p>保存时会在数据库中新增一版运行配置。当前进程不会热替换已有 Client；重启后使用新版本。Runner 的实际工作目录由部署配置管理，不随此表单保存而改变。</p>
    <div className="configuration-summary-grid">
      <div><span>Agent Runner</span><strong>{values?.agent_runner?.provider ? `${values.agent_runner.provider} / ${values.agent_runner.service_url}` : '未填写'}</strong></div>
      <div><span>Scheduler</span><strong>{values?.scheduler?.enabled ? `每 ${values.scheduler.interval}` : '停用'}</strong></div>
    </div>
    {Object.keys(fieldErrors).length > 0 ? <Alert type="error" showIcon message="以下字段未通过校验" description={<ul>{Object.entries(fieldErrors).map(([field, detail]) => <li key={field}><code>{field}</code>：{detail}</li>)}</ul> } /> : null}
  </div>
}

function SecretField({ name, clearName, label, configured, optional = false }: { name: SecretFieldName; clearName: SecretFieldName; label: string; configured: boolean; optional?: boolean }) {
  return <div className="configuration-secret-field">
    <div className="configuration-secret-label"><span>{label}{optional ? '（可选）' : ''}</span>{configured ? <Tag color="success">已配置</Tag> : <Tag>未配置</Tag>}</div>
    <Form.Item name={name}><Input.Password autoComplete="new-password" placeholder={configured ? '留空保留当前值；输入新值进行替换' : '输入新值'} /></Form.Item>
    <Form.Item name={clearName} valuePropName="checked"><Checkbox>明确清除当前值</Checkbox></Form.Item>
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

function modeLabel(mode: ConfigurationStatus['mode']) {
  return ({ setup_pending: '等待初始化', ready: '运行中', restart_required: '等待重启', configuration_error: '配置错误' } as const)[mode]
}

function validateHTTPURL(_: unknown, value?: string) {
  if (!value) return Promise.resolve()
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? Promise.resolve()
      : Promise.reject(new Error('仅支持 http 或 https 地址'))
  } catch {
    return Promise.reject(new Error('请输入完整的 http 或 https 地址'))
  }
}
