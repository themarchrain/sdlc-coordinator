import { Table, Tag } from 'antd'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalTenantSummary } from '../api/portal'
import { PageHeading } from '../components/PageHeading'
import { EmptyState, ErrorState, LoadingState } from '../components/PageState'
import { formatDateTime } from '../i18n/format'
import { useAppLocale } from '../i18n'

// SuperAdminOverviewPage 是超管侧的系统总览首页：组织规模两张统计卡 +
// 全量组织列表。超管不属于任何组织，这里只消费系统级数据，不触碰组织业务视图。
export function SuperAdminOverviewPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [tenants, setTenants] = useState<PortalTenantSummary[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [reloadKey, setReloadKey] = useState(0)

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setError(undefined)
    portalApi.superListTenants()
      .then((payload) => { if (!cancelled) setTenants(payload.tenants) })
      .catch((reason) => { if (!cancelled) setError(reason) })
      .finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [reloadKey])

  const memberTotal = useMemo(
    () => (tenants ?? []).reduce((sum, item) => sum + item.member_count, 0),
    [tenants],
  )

  return (
    <div className="org-page">
      <PageHeading eyebrow={t('superadmin:overview.eyebrow')} title={t('superadmin:overview.title')} />
      {loading ? <LoadingState /> : error ? (
        <ErrorState error={error} onRetry={() => setReloadKey((key) => key + 1)} />
      ) : (
        <>
          <section className="surface-panel">
            <div className="grid grid-cols-2 gap-6">
              <div>
                <div className="text-sm text-[var(--colorTextSecondary,#666)]">{t('superadmin:overview.tenantTotal')}</div>
                <div className="mt-1 text-3xl font-semibold">{tenants?.length ?? 0}</div>
              </div>
              <div>
                <div className="text-sm text-[var(--colorTextSecondary,#666)]">{t('superadmin:overview.memberTotal')}</div>
                <div className="mt-1 text-3xl font-semibold">{memberTotal}</div>
              </div>
            </div>
          </section>
          {tenants && tenants.length > 0 ? (
            <section className="surface-panel">
              <h3>{t('superadmin:overview.tenantList')}</h3>
              <Table<PortalTenantSummary>
                rowKey="id"
                size="small"
                dataSource={tenants}
                pagination={false}
                columns={[
                  { title: t('superadmin:overview.name'), dataIndex: 'display_name' },
                  { title: t('superadmin:overview.slug'), dataIndex: 'slug' },
                  { title: t('superadmin:overview.memberCount'), dataIndex: 'member_count', width: 90 },
                  {
                    title: t('superadmin:overview.status'),
                    dataIndex: 'status',
                    width: 100,
                    render: (status: string) => (
                      <Tag color={status === 'active' ? 'green' : 'red'}>{status === 'active' ? t('superadmin:overview.active') : t('superadmin:overview.disabled')}</Tag>
                    ),
                  },
                  { title: t('superadmin:overview.created'), dataIndex: 'created_at', render: (value: string) => formatDateTime(value, locale) },
                ]}
              />
            </section>
          ) : (
            <section className="surface-panel"><EmptyState description={t('superadmin:overview.empty')} /></section>
          )}
        </>
      )}
    </div>
  )
}
