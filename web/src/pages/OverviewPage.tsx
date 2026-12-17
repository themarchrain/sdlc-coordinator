import { ClockCircleOutlined } from '@ant-design/icons'
import { useRef, useState } from 'react'
import { Alert, Button, Modal, Segmented, Select, Table, Tooltip } from 'antd'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { adminApi } from '../api/client'
import type { AutomationMetrics, BusinessSummary, DailyAveragePoint, DailyCountPoint, DailyRatioPoint, RatioMetric } from '../api/types'
import { repositoryFilter } from '../app/searchParams'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { Sparkline, type SparklinePoint } from '../components/Sparkline'
import { StatusTag } from '../components/StatusTag'
import { useTheme } from '../theme/useTheme'
import { useRemote } from '../hooks/useRemote'
import { uiText, uiTextOr, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'

export function OverviewPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [businessWindow, setBusinessWindow] = useState<'7d' | '30d' | 'all'>('30d')
  const [metricsWindow, setMetricsWindow] = useState<'7d' | '30d' | 'all'>('30d')
  const [taskType, setTaskType] = useState('')
  const [searchParams] = useSearchParams()
  const repositoryID = searchParams.get('repository_id') || undefined
  const overview = useRemote(() => adminApi.overview({ window: businessWindow, ...repositoryFilter(searchParams) }), [businessWindow, repositoryID])
  const connectors = useRemote(() => adminApi.listConnectors({ page: 1, page_size: 20 }), [])
  const metrics = useRemote(() => adminApi.metrics({ window: metricsWindow, type: taskType, ...repositoryFilter(searchParams) }), [metricsWindow, taskType, repositoryID])
  const [detailError, setDetailError] = useState<string>()
  const refreshLock = useRef(false)
  const refreshing = overview.loading || connectors.loading || metrics.loading
  const refreshAll = () => {
    if (refreshLock.current || refreshing) return
    refreshLock.current = true
    overview.reload()
    connectors.reload()
    metrics.reload()
    queueMicrotask(() => { refreshLock.current = false })
  }

  return (
    <div>
      <PageHeading eyebrow={t('observability:overview.eyebrow')} title={t('observability:overview.title')} action={<Button loading={refreshing} disabled={refreshing} onClick={refreshAll}>{t('observability:overview.refresh')}</Button>} />
      {overview.data ? (
        <>
          {overview.error ? <Alert className="overview-refresh-alert" type="warning" showIcon message={t('observability:overview.snapshotRefreshFailed')} /> : null}
          <BusinessOutcomePanel data={overview.data.business_summary} window={businessWindow} onWindowChange={setBusinessWindow} />

          <AutomationMetricsPanel
            data={metrics.data}
            loading={metrics.loading}
            error={metrics.error}
            onRetry={metrics.reload}
            window={metricsWindow}
            taskType={taskType}
            onWindowChange={setMetricsWindow}
            onTaskTypeChange={setTaskType}
          />

          <div className="dashboard-grid">
            <section className="surface-panel failure-panel">
              <div className="panel-heading panel-heading--compact"><div><h2>{t('observability:overview.recentFailures')}</h2></div><Link to="/tasks?status=human_required">{t('observability:overview.viewHumanTasks')}</Link></div>
              <Table
                className="admin-table admin-table--compact"
                rowKey={(row) => String(row.entity_type) + String(row.entity_id)}
                size="small"
                tableLayout="fixed"
                scroll={{ x: 940 }}
                pagination={false}
                dataSource={overview.data.recent_failures}
                locale={{ emptyText: t('observability:overview.emptyFailures') }}
                columns={[
                  { title: t('observability:overview.columns.object'), width: 280, render: (_, row) => <span className="mono table-cell-wrap">{String(row.entity_type)} / {String(row.entity_id)}</span> },
                  { title: t('observability:overview.columns.status'), dataIndex: 'status', width: 150, render: (value) => <StatusTag status={String(value)} /> },
                  { title: t('observability:overview.columns.reason'), dataIndex: 'error', width: 330, render: (value) => {
                    const text = String(value || t('observability:overview.noError'))
                    return <button type="button" className="error-copy error-clamp" title={t('observability:overview.clickForFullError')} onClick={() => setDetailError(text)}>{text}</button>
                  } },
                  { title: t('observability:overview.columns.time'), dataIndex: 'occurred_at', width: 180, render: (value) => <time className="mono table-time">{formatDateTime(value, locale)}</time> },
                ]}
              />
            </section>

            <section className="surface-panel connector-watch">
              <div className="panel-heading panel-heading--compact"><div><h2>{t('observability:overview.connectors')}</h2></div><Link to="/connectors">{t('observability:overview.manageConnectors')}</Link></div>
              {connectors.loading && !connectors.data ? <LoadingState rows={2} /> : connectors.error && !connectors.data ? <ErrorState error={connectors.error} onRetry={connectors.reload} /> : (
                <>
                  {connectors.error ? <Alert className="overview-refresh-alert" type="warning" showIcon message={t('observability:overview.connectorRefreshFailed')} action={<Button size="small" onClick={connectors.reload}>{t('common:reload')}</Button>} /> : null}
                  <div className="connector-watch__list" aria-busy={connectors.loading}>
                    {connectors.data?.items.length ? connectors.data.items.map((connector) => (
                      <article key={connector.connector_id} className="connector-watch__item">
                        <div><strong>{connector.display_name}</strong><span>{connector.target_project_path || t('observability:overview.unassignedRepo')}</span></div>
                        <div className="connector-watch__health"><StatusTag status={connector.last_health_status} /><small>{connector.last_health_message || t('observability:overview.notProbed')}</small></div>
                      </article>
                    )) : <p className="muted-copy">{t('observability:overview.noConnectors')}</p>}
                  </div>
                </>
              )}
            </section>
          </div>
          <div className="snapshot-note"><ClockCircleOutlined /> {t('observability:overview.snapshotAt')} <span className="mono">{formatDateTime(overview.data.generated_at, locale)}</span></div>
          <Modal title={t('observability:overview.fullErrorTitle')} open={Boolean(detailError)} onCancel={() => setDetailError(undefined)} footer={null} width={720}>
            <pre className="error-detail mono">{detailError}</pre>
          </Modal>
        </>
      ) : overview.loading ? <LoadingState /> : overview.error ? <ErrorState error={overview.error} onRetry={overview.reload} /> : null}
    </div>
  )
}

function BusinessOutcomePanel({ data, window, onWindowChange }: {
  data: BusinessSummary
  window: '7d' | '30d' | 'all'
  onWindowChange: (value: '7d' | '30d' | 'all') => void
}) {
  const { t } = useTranslation()
  const { theme } = useTheme()
  const trendColors = theme.slots.chart.trends
  const hasSample = data.automation_success.denominator > 0
  return (
    <section className="surface-panel business-outcomes">
      <div className="panel-heading panel-heading--compact business-outcomes__heading">
        <div><h2>{t('observability:business.title')}</h2></div>
        <Segmented
          value={window}
          options={[
            { label: t('observability:business.window7d'), value: '7d' },
            { label: t('observability:business.window30d'), value: '30d' },
            { label: t('observability:business.windowAll'), value: 'all' },
          ]}
          onChange={(value) => onWindowChange(value as '7d' | '30d' | 'all')}
        />
      </div>
      <div className="business-outcomes__grid">
        <BusinessMetricCard label={t('observability:business.mrCreated')} value={formatBusinessCount(data.merge_requests_created, hasSample)} trend={countTrend(data.daily_merge_requests_created)} trendColor={trendColors.mr} trendLabel={t('observability:business.trendMr')} />
        <BusinessMetricCard label={t('observability:business.crCompleted')} value={formatBusinessCount(data.reviews_completed, hasSample)} trend={countTrend(data.daily_reviews_completed)} trendColor={trendColors.crDone} trendLabel={t('observability:business.trendCrDone')} />
        <BusinessMetricCard label={t('observability:business.crStarted')} value={formatBusinessCount(data.reviewer_takeovers, hasSample)} trend={countTrend(data.daily_reviewer_takeovers)} trendColor={trendColors.crStart} trendLabel={t('observability:business.trendCrStart')} />
        <BusinessMetricCard label={t('observability:business.avgSuccessDuration')} value={data.average_successful_run_seconds === null ? '—' : formatDuration(data.average_successful_run_seconds)} trend={avgTrend(data.daily_average_run_seconds)} trendColor={trendColors.avgDuration} trendFormat={formatDuration} trendLabel={t('observability:business.trendAvg')} />
        <BusinessMetricCard label={t('observability:business.humanRequired')} value={formatBusinessCount(data.human_required_tasks, hasSample)} detail={t('observability:business.todayAdded', { count: data.human_required_added_today })} />
      </div>
    </section>
  )
}

function countTrend(points: DailyCountPoint[]): SparklinePoint[] {
  return points.map((point) => ({ date: point.date, value: point.count }))
}

function avgTrend(points: DailyAveragePoint[]): SparklinePoint[] {
  return points.map((point) => ({ date: point.date, value: point.seconds }))
}

function BusinessMetricCard({ label, value, detail, trend, trendColor, trendFormat, trendLabel }: {
  label: string
  value: string
  detail?: string
  trend?: SparklinePoint[]
  trendColor?: string
  trendFormat?: (value: number) => string
  trendLabel?: string
}) {
  return (
    <article className="business-outcomes__card">
      <span>{label}</span>
      <strong>{value}</strong>
      {trend ? <Sparkline data={trend} color={trendColor} format={trendFormat} ariaLabel={trendLabel} /> : detail ? <small>{detail}</small> : null}
    </article>
  )
}

function AutomationMetricsPanel({
  data, loading, error, onRetry, window, taskType, onWindowChange, onTaskTypeChange,
}: {
  data?: AutomationMetrics
  loading: boolean
  error: unknown
  onRetry: () => void
  window: '7d' | '30d' | 'all'
  taskType: string
  onWindowChange: (value: '7d' | '30d' | 'all') => void
  onTaskTypeChange: (value: string) => void
}) {
  const { t } = useTranslation()
  const { theme } = useTheme()
  const ratioColors = theme.slots.chart.ratios
  return (
    <section className="surface-panel automation-metrics">
      <div className="panel-heading panel-heading--compact metrics-heading">
        <div><h2>{t('observability:metrics.title')}</h2></div>
        <div className="metrics-filters">
          <Segmented
            value={window}
            options={[
              { label: t('observability:business.window7d'), value: '7d' },
              { label: t('observability:business.window30d'), value: '30d' },
              { label: t('observability:business.windowAll'), value: 'all' },
            ]}
            onChange={(value) => onWindowChange(value as '7d' | '30d' | 'all')}
          />
          <Select
            allowClear
            value={taskType || undefined}
            placeholder={t('observability:metrics.allTaskTypes')}
            options={[
              { value: 'develop_from_issue', label: uiTextOr('observability:option.develop_from_issue', 'develop_from_issue') },
              { value: 'review_mr', label: uiTextOr('observability:option.review_mr', 'review_mr') },
              { value: 'rework_merge_request', label: uiTextOr('observability:option.rework_merge_request', 'rework_merge_request') },
            ]}
            onChange={(value) => onTaskTypeChange(value ?? '')}
          />
        </div>
      </div>
      {data ? (
        <>
          {error ? <Alert className="overview-refresh-alert" type="warning" showIcon message={t('observability:metrics.refreshFailed')} /> : null}
          <div className="automation-metric-grid">
            <RatioCard title={t('observability:metrics.currentSuccess')} metric={data.current_success} note={t('observability:metrics.currentSuccessNote')} trend={ratioTrend(data.daily_series, 'current_success')} trendColor={ratioColors.success} trendFormat={formatRatioPercent} />
            <RatioCard title={t('observability:metrics.firstRunSuccess')} metric={data.first_run_success} note={t('observability:metrics.firstRunSuccessNote')} trend={ratioTrend(data.daily_series, 'first_run_success')} trendColor={ratioColors.firstRun} trendFormat={formatRatioPercent} inferred />
            <RatioCard title={t('observability:metrics.intervention')} metric={data.intervention_triggered} note={t('observability:metrics.interventionNote')} trend={ratioTrend(data.daily_series, 'intervention_triggered')} trendColor={ratioColors.intervention} trendFormat={formatRatioPercent} inferred />
            <RatioCard title={t('observability:metrics.recovered')} metric={data.recovered_after_block} note={t('observability:metrics.recoveredNote')} trend={ratioTrend(data.daily_series, 'recovered_after_block')} trendColor={ratioColors.recovery} trendFormat={formatRatioPercent} inferred />
          </div>
          <div className="duration-section">
            <div className="duration-section__heading"><strong>{t('observability:metrics.durationTitle')}</strong><span>{t('observability:metrics.durationSample', { count: data.task_sample_count })}</span></div>
            {data.successful_run_durations.length ? <div className="duration-grid">{data.successful_run_durations.map((duration) => (
              <article className="duration-card" key={duration.worker_role}>
                <div><strong>{duration.worker_role}</strong>{duration.sample_count < 10 ? <span className="sample-warning">{t('observability:metrics.sampleLow')}</span> : null}</div>
                <small>{t('observability:metrics.sampleCount', { count: duration.sample_count })}</small>
                <div className="duration-values">
                  <span>{t('observability:metrics.average', { value: formatDuration(duration.average_seconds) })}</span>
                  <span>{t('observability:metrics.p50', { value: formatDuration(duration.p50_seconds) })}</span>
                  <span>{t('observability:metrics.p90', { value: formatDuration(duration.p90_seconds) })}</span>
                </div>
              </article>
            ))}</div> : <p className="muted-copy">{t('observability:metrics.noSamples')}</p>}
          </div>
        </>
      ) : loading ? <LoadingState rows={2} /> : error ? <ErrorState error={error} onRetry={onRetry} /> : null}
    </section>
  )
}

function RatioCard({ title, metric, note, inferred = false, trend, trendColor, trendFormat }: {
  title: string
  metric: RatioMetric
  note: string
  inferred?: boolean
  trend?: SparklinePoint[]
  trendColor?: string
  trendFormat?: (value: number) => string
}) {
  const { t } = useTranslation()
  return (
    <article className="ratio-card">
      <div className="ratio-card__title"><span>{title}</span>{inferred ? <Tooltip title={t('observability:metrics.inferredTooltip')}><span className="inferred-mark">{t('observability:metrics.inferred')}</span></Tooltip> : null}</div>
      <strong>{formatRatio(metric.value)}</strong>
      <div className="ratio-card__sample"><span>{metric.numerator} / {metric.denominator}</span>{metric.denominator > 0 && metric.denominator < 10 ? <span className="sample-warning">{t('observability:metrics.sampleLow')}</span> : null}</div>
      {trend ? <Sparkline data={trend} color={trendColor} format={trendFormat} ariaLabel={t('observability:metrics.dailyTrend', { title })} /> : null}
      <p>{note}</p>
    </article>
  )
}

function ratioTrend(points: DailyRatioPoint[], key: 'current_success' | 'first_run_success' | 'intervention_triggered' | 'recovered_after_block'): SparklinePoint[] {
  return points.map((point) => ({ date: point.date, value: point[key] }))
}

function formatRatioPercent(value: number) {
  return `${(value * 100).toFixed(0)}%`
}

function formatBusinessCount(value: number, hasSample: boolean) {
  return hasSample ? String(value) : '—'
}

function formatRatio(value: number | null) {
  return value === null ? '—' : `${(value * 100).toFixed(1)}%`
}

function formatDuration(value: number) {
  const seconds = Math.max(0, Math.round(value))
  if (seconds < 60) return uiText('common:durationSeconds', { value: seconds })
  const minutes = Math.floor(seconds / 60)
  const remainder = seconds % 60
  return remainder
    ? uiText('common:durationMinutesSeconds', { minutes, seconds: remainder })
    : uiText('common:durationMinutes', { value: minutes })
}
