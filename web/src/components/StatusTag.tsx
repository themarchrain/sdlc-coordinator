import { Tag } from 'antd'

const statusColors: Record<string, string> = {
  succeeded: 'success',
  finished: 'success',
  healthy: 'success',
  approved: 'success',
  enabled: 'success',
  ready: 'success',
  active: 'success',
  available: 'success',
  done: 'success',
  running: 'processing',
  claimed: 'processing',
  configuring: 'processing',
  published: 'processing',
  tenant_admin: 'processing',
  pending: 'default',
  member: 'default',
  retry_pending: 'warning',
  delivery_unverified: 'warning',
  paused: 'warning',
  waiting_for_confirmation: 'warning',
  waiting_upstream: 'warning',
  human_required: 'warning',
  degraded: 'warning',
  queued: 'warning',
  expired: 'warning',
  exhausted: 'warning',
  unconfigured: 'default',
  disabled: 'default',
  idle: 'default',
  skipped: 'default',
  failed: 'error',
  error: 'error',
  stuck: 'error',
  blocked: 'error',
  unavailable: 'error',
  revoked: 'error',
  unknown: 'default',
}

export function StatusTag({ status, label }: { status?: string; label?: string }) {
  const value = status || 'unknown'
  return <Tag color={statusColors[value] ?? 'default'} className="status-tag">{label ?? value}</Tag>
}
