import { Input, Table, Tag } from 'antd'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalAuditItem, type PortalAuditPage } from '../api/portal'
import { PageHeading } from '../components/PageHeading'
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
]

// AuditLogPage 是超管后台的审计查看页（全量保留、分页浏览）。
export function AuditLogPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [page, setPage] = useState<PortalAuditPage | null>(null)
  const [current, setCurrent] = useState(1)
  const [action, setAction] = useState('')
  const [tenantId, setTenantId] = useState('')

  const load = useCallback(async (targetPage: number, targetAction: string, targetTenant: string) => {
    const payload = await portalApi.superListAuditLog({
      action: targetAction || undefined,
      tenantId: targetTenant ? Number(targetTenant) : undefined,
      page: targetPage,
      pageSize: 20,
    })
    setPage(payload)
  }, [])

  useEffect(() => {
    load(current, action, tenantId).catch(() => {
      // 错误已由 request 层抛出；这里保持页面静默（列表为空）
      setPage({ items: [], total: 0, page: current, page_size: 20 })
    })
  }, [load, current, action, tenantId])

  return (
    <>
      <PageHeading eyebrow={t('superadmin:audit.title')} title={t('superadmin:audit.title')} />
      <section className="surface-panel table-panel">
        <div className="table-toolbar table-toolbar--start">
          <Input
            placeholder={t('superadmin:audit.filterPlaceholder')}
            style={{ width: 160 }}
            value={tenantId}
            onChange={(event) => {
              setCurrent(1)
              setTenantId(event.target.value.replace(/[^0-9]/g, ''))
            }}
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
        <Table<PortalAuditItem>
          rowKey="id"
          size="small"
          className="admin-table"
          tableLayout="fixed"
          scroll={{ x: 980 }}
          dataSource={page?.items ?? []}
          pagination={{
            className: 'table-pagination',
            current: page?.page ?? 1,
            pageSize: page?.page_size ?? 20,
            total: page?.total ?? 0,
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
        />
      </section>
    </>
  )
}
