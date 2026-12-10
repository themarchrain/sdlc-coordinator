import type { ReactNode } from 'react'
import { Descriptions, Tag } from 'antd'

import type { EntityKey } from '../api/types'
import { JsonViewer } from './JsonViewer'
import { StatusTag } from './StatusTag'
import { getLocaleSnapshot, uiText, uiTextOr } from '../i18n'
import { formatDateTime } from '../i18n/format'

type DataRecord = Record<string, unknown>
type DetailField = { label: string; value: unknown; wide?: boolean }

const jsonFieldsByEntity: Record<EntityKey, string[]> = {
  runs: ['input_json', 'output_json'],
  artifacts: ['metadata_json'],
  dependencies: ['metadata_json'],
  writebacks: ['request_json', 'response_json'],
  effects: ['request_json', 'response_json'],
  'inbound-events': ['payload_json', 'normalized_json'],
  'result-submissions': ['raw_payload_json', 'canonical_json'],
}

function fieldLabel(key: string) {
  return uiTextOr(`observability:fields.${key}`, humanize(key))
}

export function TaskContextDetail({ value }: { value: unknown }) {
  const context = parseRecord(value)
  if (!context) return <EmptyDetail text={uiText('observability:sections.emptyTaskContext')} />

  const issue = asRecord(context.issue)
  const mergeRequest = asRecord(context.merge_request)
  const originIssue = asRecord(context.origin_issue)
  const reworkRequest = asRecord(context.rework_request)
  const project = asRecord(context.project)
  const repos = asRecordArray(context.repos)
  const hasLineage = hasValue(context.parent_task_id) || hasValue(context.parent_run_id) || hasValue(context.next_task_index) || Boolean(asRecord(context.allowed_repos))

  return (
    <div className="structured-stack">
      {issue ? <WorkItemSection title={uiText('observability:sections.issue')} item={issue} linkLabel={uiText('observability:detail.openIssue')} /> : null}
      {mergeRequest ? <MergeRequestSection item={mergeRequest} /> : null}
      {originIssue ? <WorkItemSection title={uiText('observability:sections.originalIssue')} item={originIssue} linkLabel={uiText('observability:detail.openOriginalIssue')} /> : null}
      {reworkRequest ? <ReworkSection request={reworkRequest} /> : null}
      {project ? <ProjectSection project={project} /> : null}
      {repos.length ? <RepositorySection repos={repos} /> : null}
      {hasLineage ? <DerivedTaskSection context={context} /> : null}
      {context.workspace_strategy ? (
        <DetailSection title={uiText('observability:sections.executionEnvironment')}>
          <DetailGrid fields={[{ label: uiText('observability:sections.workspace'), value: mono(context.workspace_strategy) }]} />
        </DetailSection>
      ) : null}
    </div>
  )
}

export function EntityDetail({ entity, detail }: { entity: EntityKey; detail: DataRecord }) {
  if (entity === 'runs') return <RunDetail detail={detail} />

  const jsonFields = jsonFieldsByEntity[entity]
  const summaryEntries = Object.entries(detail).filter(([key, value]) => !jsonFields.includes(key) && hasValue(value))

  return (
    <div className="drawer-stack">
      <DetailSection title={uiText('observability:sections.basicInfo')}>
        <Descriptions bordered size="small" column={{ xs: 1, sm: 2 }} items={summaryEntries.map(([key, value]) => ({
          key,
          label: fieldLabel(key),
          span: isLongValue(key, value) ? { xs: 1, sm: 2 } : 1,
          children: renderKnownValue(key, value),
        }))} />
      </DetailSection>
      {jsonFields.map((key) => hasValue(detail[key]) ? (
        <StructuredPayload key={key} title={payloadTitle(key)} value={detail[key]} />
      ) : null)}
      <AuditJson label={uiText('observability:detail.rawEntity', { entity: entityLabel(entity) })} value={detail} />
    </div>
  )
}

export function AuditJson({ label, value }: { label: string; value: unknown }) {
  return (
    <details className="audit-json">
      <summary>{label}</summary>
      <JsonViewer label="JSON" value={value} />
    </details>
  )
}

function RunDetail({ detail }: { detail: DataRecord }) {
  const input = parseRecord(detail.input_json)
  const output = parseRecord(detail.output_json)
  const artifacts = asRecord(output?.artifacts)
  const repos = asRecordArray(input?.repos)
  const testResults = asArray(artifacts?.test_results)
  const changedFiles = asArray(artifacts?.changed_files)

  const common: Array<{ key: string; label: string; value: ReactNode | unknown }> = [
    { key: 'status', label: uiText('observability:detail.status'), value: <StatusTag status={String(detail.status ?? '')} /> },
    { key: 'worker_role', label: fieldLabel('worker_role'), value: detail.worker_role },
    { key: 'task_id', label: fieldLabel('task_id'), value: mono(detail.task_id) },
    { key: 'external_system', label: fieldLabel('external_system'), value: detail.external_system },
    { key: 'external_id', label: fieldLabel('external_id'), value: mono(detail.external_id) },
    { key: 'started_at', label: uiText('observability:detail.startedAt'), value: formatTime(detail.started_at) },
    { key: 'completed_at', label: uiText('observability:detail.completedAt'), value: formatTime(detail.completed_at) },
    { key: 'error_message', label: fieldLabel('error_message'), value: detail.error_message },
  ]

  return (
    <div className="drawer-stack">
      <DetailSection title={uiText('observability:sections.runOverview')}>
        <Descriptions bordered size="small" column={{ xs: 1, sm: 2 }} items={common.filter(({ value }) => hasRenderableValue(value)).map(({ key, label, value }) => ({
          key,
          label,
          span: key === 'error_message' ? { xs: 1, sm: 2 } : 1,
          children: value as ReactNode,
        }))} />
        <div className="detail-actions">
          {isURL(detail.external_url) ? <a href={String(detail.external_url)} target="_blank" rel="noreferrer">{uiText('observability:detail.openExternal')}</a> : null}
        </div>
      </DetailSection>

      {input ? (
        <DetailSection title={uiText('observability:sections.executionInput')}>
          <DetailGrid fields={[
            { label: uiText('observability:detail.taskType'), value: mono(input.type) },
            { label: uiText('observability:sections.workspace'), value: mono(input.workspace_strategy) },
            { label: uiText('observability:detail.objective'), value: input.objective, wide: true },
            { label: uiText('observability:detail.successCriteria'), value: listText(input.success_criteria), wide: true },
            { label: uiText('observability:detail.callback'), value: link(input.callback_url), wide: true },
          ]} />
          {repos.length ? <RepositoryList repos={repos} /> : null}
        </DetailSection>
      ) : null}

      {output ? (
        <DetailSection title={uiText('observability:sections.executionOutput')}>
          <DetailGrid fields={[
            { label: uiText('observability:detail.resultStatus'), value: output.status ? <StatusTag status={String(output.status)} /> : undefined },
            { label: uiText('observability:detail.reviewVerdict'), value: mono(artifacts?.review_verdict) },
            { label: uiText('observability:detail.deliveryBranch'), value: mono(artifacts?.delivery_branch) },
            { label: 'Commit SHA', value: mono(artifacts?.commit_sha) },
            { label: uiText('observability:detail.summary'), value: output.summary, wide: true },
            { label: uiText('observability:detail.reviewTestSummary'), value: artifacts?.review_test_summary, wide: true },
          ]} />
          {changedFiles.length ? <ValueList title={uiText('observability:detail.changedFiles')} values={changedFiles} monoValues /> : null}
          {testResults.length ? <TestResultList values={testResults} /> : null}
          {asArray(artifacts?.review_findings).length ? <ValueList title={uiText('observability:detail.reviewFindings')} values={asArray(artifacts?.review_findings)} /> : null}
          {asRecordArray(output.writebacks).length ? <IntentList title={uiText('observability:detail.writebackIntents')} values={asRecordArray(output.writebacks)} /> : null}
          {asRecordArray(output.effects).length ? <IntentList title={uiText('observability:detail.effectIntents')} values={asRecordArray(output.effects)} /> : null}
        </DetailSection>
      ) : null}

      <AuditJson label={uiText('observability:detail.rawEntity', { entity: 'Run' })} value={detail} />
    </div>
  )
}

function WorkItemSection({ title, item, linkLabel }: { title: string; item: DataRecord; linkLabel: string }) {
  return (
    <DetailSection title={title}>
      <DetailGrid fields={[
        { label: uiText('observability:detail.iid'), value: mono(item.iid) },
        { label: uiText('observability:detail.title'), value: item.title },
        { label: uiText('observability:detail.description'), value: item.description, wide: true },
        { label: uiText('observability:detail.objective'), value: item.objective, wide: true },
        { label: uiText('observability:detail.acceptance'), value: item.acceptance_criteria, wide: true },
        { label: uiText('observability:detail.assignee'), value: people(item.assignees) },
      ]} />
      {isURL(item.url) ? <div className="detail-actions"><a href={String(item.url)} target="_blank" rel="noreferrer">{linkLabel}</a></div> : null}
    </DetailSection>
  )
}

function MergeRequestSection({ item }: { item: DataRecord }) {
  return (
    <DetailSection title={uiText('observability:sections.mergeRequest')}>
      <DetailGrid fields={[
        { label: uiText('observability:detail.iid'), value: mono(item.iid) },
        { label: uiText('observability:detail.title'), value: item.title },
        { label: uiText('observability:detail.status'), value: item.state ? <StatusTag status={String(item.state)} /> : undefined },
        { label: uiText('observability:detail.reviewMode'), value: mono(item.review_mode) },
        { label: uiText('observability:detail.sourceBranch'), value: mono(item.source_branch) },
        { label: uiText('observability:detail.targetBranch'), value: mono(item.target_branch) },
        { label: 'Head SHA', value: mono(item.head_sha ?? item.expected_head_sha) },
        { label: 'Base SHA', value: mono(item.base_sha) },
        { label: uiText('observability:detail.author'), value: person(item.author) },
        { label: uiText('observability:detail.description'), value: item.description, wide: true },
      ]} />
      {isURL(item.url) ? <div className="detail-actions"><a href={String(item.url)} target="_blank" rel="noreferrer">{uiText('observability:detail.openMr')}</a></div> : null}
    </DetailSection>
  )
}

function ReworkSection({ request }: { request: DataRecord }) {
  return (
    <DetailSection title={uiText('observability:sections.rework')}>
      <DetailGrid fields={[
        { label: uiText('observability:detail.manualRequest'), value: request.context, wide: true },
        { label: uiText('observability:detail.requester'), value: person(request.requester) },
        { label: 'Discussion ID', value: mono(request.discussion_id) },
        { label: 'Note ID', value: mono(request.note_id) },
        { label: uiText('observability:detail.commentUrl'), value: link(request.note_url, uiText('observability:detail.openComment')) },
      ]} />
    </DetailSection>
  )
}

function ProjectSection({ project }: { project: DataRecord }) {
  return (
    <DetailSection title={uiText('observability:sections.project')}>
      <DetailGrid fields={[
        { label: uiText('observability:detail.projectPath'), value: mono(project.path) },
        { label: uiText('observability:detail.projectId'), value: mono(project.id) },
      ]} />
    </DetailSection>
  )
}

function DerivedTaskSection({ context }: { context: DataRecord }) {
  return (
    <DetailSection title={uiText('observability:sections.derived')}>
      <DetailGrid fields={[
        { label: uiText('observability:detail.parentTask'), value: mono(context.parent_task_id) },
        { label: uiText('observability:detail.parentRun'), value: mono(context.parent_run_id) },
        { label: uiText('observability:detail.taskIndex'), value: mono(context.next_task_index) },
        { label: uiText('observability:detail.repoScope'), value: repositoryScope(context.allowed_repos), wide: true },
      ]} />
    </DetailSection>
  )
}

function RepositorySection({ repos }: { repos: DataRecord[] }) {
  return <DetailSection title={uiText('observability:sections.repositories')}><RepositoryList repos={repos} /></DetailSection>
}

function RepositoryList({ repos }: { repos: DataRecord[] }) {
  return (
    <div className="repo-list">
      {repos.map((repo, index) => (
        <div className="repo-row" key={`${String(repo.name ?? repo.url ?? 'repo')}-${index}`}>
          <div><strong>{String(repo.name ?? uiText('observability:detail.unnamedRepo'))}</strong><span>{link(repo.url)}</span></div>
          <div><span className="mono">{String(repo.branch ?? '—')}</span><Tag>{String(repo.access ?? 'unknown')}</Tag></div>
        </div>
      ))}
    </div>
  )
}

function StructuredPayload({ title, value }: { title: string; value: unknown }) {
  const parsed = parseMaybeJSON(value)
  if (!asRecord(parsed)) return <DetailSection title={title}><div className="detail-empty">{String(parsed ?? '—')}</div></DetailSection>
  return <DetailSection title={title}><GenericRecord record={parsed as DataRecord} /></DetailSection>
}

function GenericRecord({ record }: { record: DataRecord }) {
  return (
    <div className="generic-record">
      {Object.entries(record).map(([key, value]) => {
        const nested = asRecord(value)
        if (nested) return <div className="generic-record__group" key={key}><strong>{fieldLabel(key)}</strong><GenericRecord record={nested} /></div>
        if (Array.isArray(value)) return <ValueList key={key} title={fieldLabel(key)} values={value} />
        return <DetailGrid key={key} fields={[{ label: fieldLabel(key), value: renderKnownValue(key, value) }]} />
      })}
    </div>
  )
}

function DetailSection({ title, children }: { title: string; children: ReactNode }) {
  return <section className="detail-section"><h3>{title}</h3>{children}</section>
}

function DetailGrid({ fields }: { fields: DetailField[] }) {
  const visible = fields.filter((field) => hasRenderableValue(field.value))
  if (!visible.length) return <EmptyDetail text={uiText('observability:sections.noFields')} />
  return (
    <dl className="detail-grid">
      {visible.map((field) => <div className={field.wide ? 'detail-grid__wide' : undefined} key={field.label}><dt>{field.label}</dt><dd>{field.value as ReactNode}</dd></div>)}
    </dl>
  )
}

function ValueList({ title, values, monoValues = false }: { title: string; values: unknown[]; monoValues?: boolean }) {
  return (
    <div className="value-list">
      <div className="value-list__title">{title}</div>
      <ul>{values.map((value, index) => <li className={monoValues ? 'mono' : ''} key={index}>{renderListValue(value)}</li>)}</ul>
    </div>
  )
}

function TestResultList({ values }: { values: unknown[] }) {
  return (
    <div className="value-list">
      <div className="value-list__title">{uiText('observability:detail.testResults')}</div>
      <div className="test-result-list">{values.map((value, index) => {
        const result = asRecord(value)
        if (!result) return <div key={index}>{String(value)}</div>
        return <div className="test-result" key={index}><div><strong className="mono">{String(result.command ?? uiText('observability:detail.testIndex', { index: index + 1 }))}</strong>{typeof result.passed === 'boolean' ? <StatusTag status={result.passed ? 'succeeded' : 'failed'} /> : null}</div><p>{String(result.summary ?? result.output ?? '—')}</p></div>
      })}</div>
    </div>
  )
}

function IntentList({ title, values }: { title: string; values: DataRecord[] }) {
  return (
    <div className="value-list">
      <div className="value-list__title">{title}</div>
      <div className="intent-list">{values.map((value, index) => (
        <div className="intent-row" key={`${String(value.kind ?? 'intent')}-${index}`}>
          <strong>{String(value.kind ?? uiText('observability:detail.untypedIntent'))}</strong>
          <span>{String(value.project_id ?? value.target ?? value.dedupe_key ?? '—')}</span>
        </div>
      ))}</div>
    </div>
  )
}

function EmptyDetail({ text }: { text: string }) {
  return <div className="detail-empty">{text}</div>
}

function parseRecord(value: unknown): DataRecord | undefined {
  return asRecord(parseMaybeJSON(value))
}

function parseMaybeJSON(value: unknown): unknown {
  if (typeof value !== 'string') return value
  const trimmed = value.trim()
  if (!trimmed) return undefined
  try { return JSON.parse(trimmed) } catch { return value }
}

function asRecord(value: unknown): DataRecord | undefined {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as DataRecord : undefined
}

function asRecordArray(value: unknown): DataRecord[] {
  return Array.isArray(value) ? value.map(asRecord).filter((item): item is DataRecord => Boolean(item)) : []
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : []
}

function people(value: unknown): ReactNode {
  const values = asArray(value).map(person).filter(Boolean)
  return values.length ? <div className="people-list">{values.map((value, index) => <Tag key={index}>{value}</Tag>)}</div> : undefined
}

function person(value: unknown): string | undefined {
  const entry = asRecord(value)
  if (!entry) return typeof value === 'string' ? value : undefined
  const name = String(entry.name ?? '').trim()
  const username = String(entry.username ?? '').trim()
  const email = String(entry.email ?? '').trim()
  const identity = name && username && name !== username ? uiText('common:personWithUsername', { name, username }) : username || name || email || String(entry.id ?? '')
  if (!identity) return undefined
  return email && email !== identity ? `${identity} · ${email}` : identity
}

function repositoryScope(value: unknown): ReactNode {
  const scope = asRecord(value)
  if (!scope) return undefined
  const writable = asArray(scope.writable).map(String)
  const readable = asArray(scope.readable).map(String)
  if (!writable.length && !readable.length) return undefined
  return <div className="scope-list">{writable.map((repo) => <span key={`w-${repo}`}><Tag color="processing">{uiText('observability:detail.writable')}</Tag><span className="mono">{repo}</span></span>)}{readable.map((repo) => <span key={`r-${repo}`}><Tag>{uiText('observability:detail.readonly')}</Tag><span className="mono">{repo}</span></span>)}</div>
}

function mono(value: unknown): ReactNode {
  return hasValue(value) ? <span className="mono detail-break">{String(value)}</span> : undefined
}

function link(value: unknown, label?: string): ReactNode {
  return isURL(value) ? <a href={String(value)} target="_blank" rel="noreferrer">{label ?? String(value)}</a> : undefined
}

function listText(value: unknown): ReactNode {
  const values = asArray(value)
  return values.length ? values.map(String).join(uiText('common:listSeparator')) : undefined
}

function renderKnownValue(key: string, value: unknown): ReactNode {
  if (!hasValue(value)) return '—'
  if (key === 'status') return <StatusTag status={String(value)} />
  if (key.endsWith('_at')) return formatTime(value)
  if (key === 'external_url' || key === 'url') return link(value)
  if (typeof value === 'boolean') return value ? uiText('common:yes') : uiText('common:no')
  if (key.endsWith('_id') || key === 'dedupe_key' || key === 'payload_hash' || key === 'operation_marker') return mono(value)
  return String(value)
}

function renderListValue(value: unknown): ReactNode {
  if (isURL(value)) return link(value)
  if (asRecord(value)) return Object.entries(value as DataRecord).map(([key, child]) => `${fieldLabel(key)}: ${String(child ?? '—')}`).join(uiText('common:listSeparator'))
  return String(value ?? '—')
}

function hasValue(value: unknown) {
  return value !== undefined && value !== null && value !== ''
}

function hasRenderableValue(value: unknown) {
  return value !== undefined && value !== null && value !== '' && value !== false
}

function isURL(value: unknown) {
  return typeof value === 'string' && /^https?:\/\//i.test(value)
}

function isLongValue(key: string, value: unknown) {
  return ['error_message', 'dedupe_key', 'external_url', 'operation_marker'].includes(key) || String(value ?? '').length > 64
}

function formatTime(value: unknown) {
  return formatDateTime(value, getLocaleSnapshot().locale, { hourCycle: 'h23' })
}

function humanize(value: string) {
  return value.replaceAll('_', ' ').replace(/\b\w/g, (letter) => letter.toUpperCase())
}

function payloadTitle(key: string) {
  return uiTextOr(`observability:payload.${key}`, humanize(key))
}

function entityLabel(entity: EntityKey) {
  return ({
    runs: 'Run', artifacts: 'Artifact', dependencies: 'Dependency', writebacks: 'Writeback', effects: 'Effect',
    'inbound-events': 'Inbound Event', 'result-submissions': 'Result Submission',
  } as Record<EntityKey, string>)[entity]
}
