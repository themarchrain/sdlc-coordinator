import { useEffect, useMemo, useState } from 'react'
import { Button, Descriptions, Drawer, Form, Input, Select, Space, Table, Timeline } from 'antd'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import { useWorkspaceSession } from '../app/workspaceSession'
import { AgentIcon } from '../components/AgentIcon'
import { agentProviderLabel } from '../content/agent-providers'
import { StopControl } from '../components/StopControl'
import type { AgentExecution, AgentExecutionDetail, AgentExecutionEvent, Query } from '../api/types'
import { patchSearchParams } from '../app/searchParams'
import { PageHeading } from '../components/PageHeading'
import { ErrorState, LoadingState } from '../components/PageState'
import { RowTrigger } from '../components/RowTrigger'
import { StatusTag } from '../components/StatusTag'
import type { EventTypeSlots } from '../themes/types'
import { useTheme } from '../theme/useTheme'
import { useRemote } from '../hooks/useRemote'
import { getLocaleSnapshot, uiText, uiTextOr } from '../i18n'
import { formatDateTime, formatNumber as formatLocaleNumber } from '../i18n/format'

const statuses = ['accepted', 'starting', 'running', 'succeeded', 'failed', 'cancelled', 'interrupted']
const roles = ['ReviewerWorker', 'DeveloperWorker']
const providers = ['codex-cli', 'claude-cli', 'pi-cli']
const filterKeys = ['provider', 'status', 'role', 'task_id', 'run_id'] as const

export function AgentObservabilityPage() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(5)
  const [searchParams, setSearchParams] = useSearchParams()
  const [form] = Form.useForm()
  const filters = useMemo(() => Object.fromEntries(filterKeys.flatMap((key) => {
    const value = searchParams.get(key)
    return value ? [[key, value]] : []
  })) as Query, [searchParams])
  const selectedID = searchParams.get('execution_id') || searchParams.get('run_id') || undefined
  const summary = useRemote(() => adminApi.agentExecutionSummary(filters), [JSON.stringify(filters)])
  const query = JSON.stringify([filters, page, pageSize])
  const executions = useRemote(() => adminApi.listAgentExecutions({ ...filters, page, page_size: pageSize }), [query], true)

  useEffect(() => {
    form.setFieldsValue(Object.fromEntries(filterKeys.map((key) => [key, filters[key]])))
  }, [filters, form])

  function submit(values: Record<string, unknown>) {
    setPage(1)
    setSearchParams(patchSearchParams(searchParams, Object.fromEntries(filterKeys.map((key) => [key, values[key] ? String(values[key]).trim() : undefined]))))
  }

  function clear() {
    setPage(1)
    form.resetFields()
    setSearchParams(patchSearchParams(searchParams, Object.fromEntries([...filterKeys.map((key) => [key, undefined]), ['execution_id', undefined]])))
  }

  return <div>
    <PageHeading eyebrow={t('observability:agent.eyebrow')} title={t('observability:agent.title')} action={<Button onClick={() => { summary.reload(); executions.reload() }}>{t('observability:agent.refresh')}</Button>} />
    {summary.loading ? <LoadingState /> : summary.error ? <ErrorState error={summary.error} onRetry={summary.reload} /> : summary.data ? <ExecutionSummaryPanel data={summary.data} /> : null}

    <section className="surface-panel filter-panel codex-filter-panel">
      <Form form={form} layout="inline" onFinish={submit}>
        <Form.Item name="provider"><Select allowClear placeholder={t('observability:agent.providerAll')} options={providers.map((value) => ({ value, label: <span className="agent-provider-label"><AgentIcon provider={value} />{agentProviderLabel(value)}</span> }))} style={{ width: 180 }} /></Form.Item>
        <Form.Item name="status"><Select allowClear placeholder={t('observability:agent.statusPlaceholder')} options={statuses.map((value) => ({ value, label: statusLabel(value) }))} style={{ width: 170 }} /></Form.Item>
        <Form.Item name="role"><Select allowClear placeholder={t('observability:agent.rolePlaceholder')} options={roles.map((value) => ({ value }))} style={{ width: 180 }} /></Form.Item>
        <Form.Item name="task_id"><Input allowClear placeholder={t('observability:agent.taskIdPlaceholder')} /></Form.Item>
        <Form.Item name="run_id"><Input allowClear placeholder={t('observability:agent.runIdPlaceholder')} /></Form.Item>
        <Form.Item><Space><Button type="primary" htmlType="submit">{t('observability:agent.query')}</Button><Button onClick={clear}>{t('observability:agent.clear')}</Button></Space></Form.Item>
      </Form>
    </section>

    <section className="surface-panel table-panel">
      {executions.error && !executions.data ? <ErrorState error={executions.error} onRetry={executions.reload} /> : (
        <>
          {executions.error ? <div className="mb-3"><ErrorState error={executions.error} onRetry={executions.reload} /></div> : null}
          <Table<AgentExecution>
        className="admin-table admin-table--row-click"
        rowKey="execution_id"
        loading={executions.loading}
        dataSource={executions.data?.items ?? []}
        onRow={(row) => ({ onClick: () => {
          if (window.getSelection()?.toString()) return
          setSearchParams(patchSearchParams(searchParams, { execution_id: row.execution_id }))
        } })}
        pagination={{ current: page, pageSize, total: executions.data?.total ?? 0, showSizeChanger: true, pageSizeOptions: [5, 10, 20, 50], showTotal: (total) => t('common:total', { count: total }), onChange: setPage, onShowSizeChange: (_current, size) => { setPage(1); setPageSize(size) } }}
        scroll={{ x: 1332 }}
        columns={[
          { title: t('observability:agent.columns.execution'), dataIndex: 'execution_id', width: 260, render: (value) => value ? <RowTrigger label={String(value)} onClick={() => setSearchParams(patchSearchParams(searchParams, { execution_id: String(value) }))} /> : '—' },
          { title: t('observability:agent.columns.status'), dataIndex: 'status', width: 120, render: (value) => <StatusTag status={value} /> },
          { title: t('observability:agent.columns.provider'), dataIndex: 'provider', width: 152, render: (value) => <span className="mono"><span className="agent-provider-label"><AgentIcon provider={value} />{agentProviderLabel(value) || '—'}</span></span> },
          { title: t('observability:agent.columns.role'), width: 190, render: (_, row) => <div><strong>{row.role}</strong><small className="table-secondary">{taskTypeLabel(row.task_type)}</small></div> },
          { title: t('observability:agent.columns.model'), width: 180, render: (_, row) => <div><span className="mono">{row.model || '—'}</span><small className="table-secondary">{row.effort || '—'}</small></div> },
          { title: t('observability:agent.columns.repository'), dataIndex: 'repository', width: 220, render: (value) => <span className="mono table-cell-wrap">{value || '—'}</span> },
          { title: t('observability:agent.columns.duration'), dataIndex: 'duration_seconds', width: 100, render: formatDuration },
          { title: t('observability:agent.columns.startedAt'), dataIndex: 'started_at', width: 180, render: (value) => formatTime(value) },
        ]}
          />
        </>
      )}
    </section>
    <AgentExecutionDrawer executionID={selectedID} onClose={() => setSearchParams(patchSearchParams(searchParams, { execution_id: undefined, run_id: undefined }))} />
  </div>
}

function ExecutionSummaryPanel({ data }: { data: import('../api/types').AgentExecutionSummary }) {
  const { t } = useTranslation()
  const success = data.total_executions ? (data.status_counts.succeeded ?? 0) / data.total_executions : null
  const cache = data.cache_hit_ratio
  return <section className="surface-panel codex-summary">
    <div className="codex-summary__facts">
      <Metric label={t('observability:agent.summary.total')} value={formatNumber(data.total_executions)} note={t('observability:agent.summary.turns', { count: data.turn_count })} />
      <Metric label={t('observability:agent.summary.success')} value={formatPercent(success)} note={t('observability:agent.summary.successCount', { count: data.status_counts.succeeded ?? 0 })} />
      <Metric label={t('observability:agent.summary.average')} value={formatDuration(data.average_duration_seconds)} note={t('observability:agent.summary.p50', { value: formatDuration(data.p50_duration_seconds) })} />
      <Metric label={t('observability:agent.summary.p90')} value={formatDuration(data.p90_duration_seconds)} note={t('observability:agent.summary.p90Note')} />
      <Metric label={t('observability:agent.summary.cache')} value={formatPercent(cache)} note={t('observability:agent.summary.cachedTokens', { count: data.cached_input_tokens })} />
      <Metric label={t('observability:agent.summary.errors')} value={formatNumber(data.error_count)} note={t('observability:agent.summary.timeouts', { count: data.timeout_count })} />
    </div>
    <div className="codex-token-ledger" aria-label={t('observability:agent.tokens.aria')}>
      <div><span>{t('observability:agent.tokens.input')}</span><strong>{formatNumber(data.input_tokens)}</strong></div>
      <div><span>{t('observability:agent.tokens.cached')}</span><strong>{formatNumber(data.cached_input_tokens)}</strong></div>
      <div><span>{t('observability:agent.tokens.output')}</span><strong>{formatNumber(data.output_tokens)}</strong></div>
      <div className="codex-token-ledger__track" aria-hidden="true"><i style={{ width: `${Math.min(100, (cache ?? 0) * 100)}%` }} /></div>
    </div>
  </section>
}

function Metric({ label, value, note }: { label: string; value: string; note: string }) {
  return <div className="codex-metric"><span>{label}</span><strong>{value}</strong><small>{note}</small></div>
}

function AgentExecutionDrawer({ executionID, onClose }: { executionID?: string; onClose: () => void }) {
  const tenantID = useWorkspaceSession().session?.scope.tenant?.id
  const detail = useRemote(async () => ({ executionID, tenantID, detail: await adminApi.getAgentExecution(executionID!) }), [executionID, tenantID], Boolean(executionID))
  const snapshot = detail.data?.executionID === executionID && detail.data?.tenantID === tenantID ? detail.data?.detail : undefined
  return <Drawer width="min(820px, 100vw)" open={Boolean(executionID)} onClose={onClose} destroyOnClose title={<span className="mono">{executionID}</span>}>
    {detail.loading ? <LoadingState /> : detail.error ? <ErrorState error={detail.error} onRetry={detail.reload} /> : snapshot ? <><StopControl target="execution" id={executionID!} canStop={snapshot.can_stop === true} initialStop={snapshot.stop} onChanged={detail.reload} /><ExecutionDetailBody data={snapshot} /></> : null}
  </Drawer>
}

function ExecutionDetailBody({ data }: { data: AgentExecutionDetail }) {
  const { t } = useTranslation()
  const { theme } = useTheme()
  const usage = executionUsage(data.events)
  return <div className="drawer-stack">
    <div className="detail-actions"><Link to={`/tasks?task_id=${encodeURIComponent(data.task_id)}`}>{t('observability:agent.detail.viewTask')}</Link><Link to={`/explorer?entity=runs&run_id=${encodeURIComponent(data.run_id)}`}>{t('observability:agent.detail.viewRun')}</Link></div>
    <Descriptions size="small" bordered column={{ xs: 1, sm: 2 }} items={[
      { key: 'status', label: t('observability:agent.detail.status'), children: <StatusTag status={data.status} /> },
      { key: 'provider', label: t('observability:agent.detail.provider'), children: <span className="mono"><span className="agent-provider-label"><AgentIcon provider={data.provider} />{agentProviderLabel(data.provider) || '—'}</span></span> },
      { key: 'role', label: t('observability:agent.detail.role'), children: data.role },
      { key: 'model', label: t('observability:agent.detail.model'), children: <span className="mono">{data.model || '—'}</span> },
      { key: 'effort', label: t('observability:agent.detail.effort'), children: data.effort || '—' },
      { key: 'repository', label: t('observability:agent.detail.repository'), span: { xs: 1, sm: 2 }, children: <span className="mono">{data.repository || '—'}</span> },
      { key: 'duration', label: t('observability:agent.detail.duration'), children: formatDuration(data.duration_seconds) },
      { key: 'tokens', label: t('observability:agent.detail.tokens'), span: { xs: 1, sm: 2 }, children: usage ? t('observability:agent.detail.tokenLine', { input: formatNumber(usage.input), cached: formatNumber(usage.cached), output: formatNumber(usage.output) }) : '—' },
      { key: 'cost', label: t('observability:agent.detail.cost'), children: usage?.cost === undefined ? '—' : `$${usage.cost.toFixed(4)}` },
      { key: 'error', label: t('observability:agent.detail.error'), children: data.error_code || '—' },
    ]} />
    <section><div className="section-label">{t('observability:agent.detail.events')}</div><Timeline items={data.events.map((event) => ({
      color: eventTypeColor(event.type, theme.slots.eventType),
      children: <div className="timeline-entry"><div><strong>{event.type}</strong><span className="mono">#{event.seq}</span></div><p>{eventSummary(event.payload)}</p><time>{formatTime(event.occurred_at)}</time></div>,
    }))} /></section>
  </div>
}

export function eventTypeColor(type: string, slots: EventTypeSlots) {
  return type === 'codex_error' || type === 'claude_error' || type === 'pi_error'
    ? slots.error
    : type === 'codex_usage' || type === 'claude_usage' || type === 'pi_usage'
      ? slots.usage
      : slots.info
}

function eventSummary(payload: Record<string, unknown>) {
  const values = Object.entries(payload).map(([key, value]) => `${key}: ${formatPayloadValue(value)}`)
  return values.length ? values.join(' · ') : uiText('observability:agent.emptyPayload')
}

function formatPayloadValue(value: unknown) {
  return typeof value === 'object' && value !== null ? JSON.stringify(value) : String(value)
}

function formatNumber(value: number) {
  return formatLocaleNumber(value ?? 0, getLocaleSnapshot().locale)
}

type ExecutionUsage = { input: number; cached: number; output: number; cost?: number }

// claude 的终态 claude_result 携带整会话累计 usage（部分兼容中转的中间
// claude_usage 全是零）；有终态取终态，否则累加逐回合事件（codex 与兜底）。
// claude 口径与汇总页一致：缓存读/写在 Anthropic 语义里与 input_tokens
// 互斥，折入输入总数使「其中缓存」呈子集关系；codex 的 input 已含缓存。
function executionUsage(events: AgentExecutionEvent[]): ExecutionUsage | undefined {
  // pi 的 pi_usage 是逐条 assistant 消息的用量（带工具回合时会多次出现）。
  // 三种协议下 input 均已扣除缓存（与 cacheRead、cacheWrite 互斥），
  // 折入输入总数以与汇总页的其中缓存子集口径一致；cost 仅在有价格时累计。
  const piTurnEvents = events.filter((event) => event.type === 'pi_usage')
  if (piTurnEvents.length) {
    return piTurnEvents.reduce<ExecutionUsage>((total, event) => {
      const usage = isRecord(event.payload.usage) ? event.payload.usage : {}
      const cacheRead = toNumber(usage.cacheRead)
      const cacheWrite = toNumber(usage.cacheWrite)
      total.input += toNumber(usage.input) + cacheRead + cacheWrite
      total.cached += cacheRead
      total.output += toNumber(usage.output)
      const cost = isRecord(usage.cost) ? toNumber(usage.cost.total) : 0
      if (cost > 0) total.cost = (total.cost ?? 0) + cost
      return total
    }, { input: 0, cached: 0, output: 0 })
  }
  const result = [...events].reverse().find((event) => event.type === 'claude_result')
  const resultUsage = result && isRecord(result.payload.usage) ? result.payload.usage : undefined
  if (result && resultUsage) {
    return {
      input: toNumber(resultUsage.input_tokens) + toNumber(resultUsage.cache_read_input_tokens) + toNumber(resultUsage.cache_creation_input_tokens),
      cached: toNumber(resultUsage.cache_read_input_tokens),
      output: toNumber(resultUsage.output_tokens),
      cost: toNumber(result.payload.total_cost_usd) || undefined,
    }
  }
  const turnEvents = events.filter((event) => event.type === 'codex_usage' || event.type === 'claude_usage')
  if (!turnEvents.length) return undefined
  return turnEvents.reduce<ExecutionUsage>((total, event) => {
    const usage = isRecord(event.payload.usage) ? event.payload.usage : event.payload
    total.input += toNumber(usage.input_tokens) + toNumber(usage.cache_read_input_tokens) + toNumber(usage.cache_creation_input_tokens)
    total.cached += toNumber(usage.cache_read_input_tokens) + toNumber(usage.cached_input_tokens)
    total.output += toNumber(usage.output_tokens)
    return total
  }, { input: 0, cached: 0, output: 0 })
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function toNumber(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}
function formatPercent(value: number | null) { return value === null ? '—' : `${(value * 100).toFixed(1)}%` }
function formatDuration(value?: number) {
  if (value === undefined || value === null) return '—'
  return value < 60
    ? uiText('common:durationSeconds', { value: value.toFixed(1) })
    : uiText('common:durationMinutes', { value: (value / 60).toFixed(1) })
}
function formatTime(value?: string) { return formatDateTime(value, getLocaleSnapshot().locale) }
function taskTypeLabel(value: string) { return uiTextOr(`observability:option.${value}`, value) }
function statusLabel(value: string) { return uiTextOr(`observability:option.${value}`, value) }
