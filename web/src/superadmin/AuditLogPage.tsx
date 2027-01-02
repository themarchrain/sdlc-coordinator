import { Input, Table, Tag } from 'antd'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalAuditItem } from '../api/portal'
import { ErrorState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { useRemote } from '../hooks/useRemote'
import { useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'

const actionOptions = [
  { value: '', labelKey: 'superadmin:audit.allActions' },
  { value: 'support_access.entered', labelKey: 'superadmin:audit.actionEntered' },
  { value: 'support_access.exited', labelKey: 'superadmin:audit.actionExited' },
  { value: 'tenant.created', labelKey: 'superadmin:audit.tenantCreated' },
  { value: 'tenant.updated', labelKey: 'superadmin:audit.tenantUpdated' },
  { value: 'tenant.disabled', labelKey: 'superadmin:audit.tenantDisabled' },
  { value: 'tenant.restored', labelKey: 'superadmin:audit.tenantRestored' },
  { value: 'tenant_admin.provisioned', labelKey: 'superadmin:audit.adminProvisioned' },
  { value: 'password.reset', labelKey: 'superadmin:audit.passwordReset' },
  { value: 'member.added', labelKey: 'superadmin:audit.memberAdded' },
  { value: 'member.removed', labelKey: 'superadmin:audit.memberRemoved' },
  { value: 'invite.issued', labelKey: 'superadmin:audit.inviteIssued' },
  { value: 'invite.revoked', labelKey: 'superadmin:audit.inviteRevoked' },
  { value: 'runner_assignments.updated', labelKey: 'superadmin:audit.runnerAssignmentsUpdated' },
  { value: 'runner_instance.created', labelKey: 'superadmin:audit.runnerInstanceCreated' },
  { value: 'runner_instance.updated', labelKey: 'superadmin:audit.runnerInstanceUpdated' },
  { value: 'runner_instance.deleted', labelKey: 'superadmin:audit.runnerInstanceDeleted' },
  { value: 'runner_instance.auto_released', labelKey: 'superadmin:audit.runnerInstanceAutoReleased' },
]

// AuditLogPage 是超管后台的审计查看页（全量保留、分页浏览）。
export function AuditLogPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [tenantInput, setTenantInput] = useState('')
  const [tenantFilter, setTenantFilter] = useState('')
  const [current, setCurrent] = useState(1)
  const [action, setAction] = useState('')
  const audit = useRemote(() => portalApi.superListAuditLog({
    action: action || undefined,
    tenantId: tenantFilter ? Number(tenantFilter) : undefined,
    page: current,
    pageSize: 20,
  }), [action, tenantFilter, current])

  useEffect(() => {
    if (tenantInput === tenantFilter) return
    const timer = window.setTimeout(() => {
      setTenantFilter(tenantInput)
      setCurrent(1)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [tenantInput, tenantFilter])

  const applyTenantFilter = () => {
    if (tenantInput === tenantFilter && current === 1) {
      audit.reload()
      return
    }
    setTenantFilter(tenantInput)
    setCurrent(1)
  }

  return (
    <>
      <PageHeading eyebrow={t('superadmin:audit.title')} title={t('superadmin:audit.title')} />
      <section className="surface-panel table-panel">
        <div className="table-toolbar table-toolbar--start">
          <Input
            placeholder={t('superadmin:audit.filterPlaceholder')}
            style={{ width: 160 }}
            inputMode="numeric"
            value={tenantInput}
            onChange={(event) => setTenantInput(event.target.value.replace(/[^0-9]/g, ''))}
            onPressEnter={applyTenantFilter}
          />
          <select
            aria-label={t('superadmin:audit.filterAria')}
            value={action}
            onChange={(event) => {
              setCurrent(1)
              setAction(event.target.value)
            }}
            className="rounded border px-2 py-1"
          >
            {actionOptions.map((option) => (
              <option key={option.value} value={option.value}>{t(option.labelKey)}</option>
            ))}
          </select>
        </div>
        {audit.error ? <ErrorState error={audit.error} onRetry={audit.reload} /> : <Table<PortalAuditItem>
          rowKey="id"
          size="small"
          className="admin-table"
          tableLayout="fixed"
          scroll={{ x: 980 }}
          loading={audit.loading}
          dataSource={audit.data?.items ?? []}
          pagination={{
            className: 'table-pagination',
            current,
            pageSize: 20,
            total: audit.data?.total ?? 0,
            onChange: (next) => setCurrent(next),
            showSizeChanger: false,
          }}
          columns={[
            { title: t('superadmin:audit.time'), dataIndex: 'created_at', width: 170, render: (value: string) => formatDateTime(value, locale) },
            { title: t('superadmin:audit.actor'), dataIndex: 'actor_username', width: 120 },
            { title: t('superadmin:audit.sourceIP'), dataIndex: 'source_ip', width: 140, render: (value: string | undefined) => value || '—' },
            { title: t('superadmin:audit.tenant'), dataIndex: 'tenant_id', width: 80, render: (value: number | null) => value ?? '—' },
            {
              title: t('superadmin:audit.action'),
              dataIndex: 'action',
              width: 200,
              render: (value: string) => <Tag>{value}</Tag>,
            },
            { title: t('superadmin:audit.detail'), dataIndex: 'detail' },
          ]}
        />}
      </section>
    </>
  )
}
