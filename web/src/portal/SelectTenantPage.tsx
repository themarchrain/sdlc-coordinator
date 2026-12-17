import { Button, Card, Spin, Tag } from 'antd'
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalSessionPayload, type PortalTenantOption } from '../api/portal'
import { saveCurrentAccount } from '../app/accountRegistry'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

// SelectTenantPage 是一人多组织登录后的组织选择页；选择即
// 换发会话作用域。
export function SelectTenantPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [session, setSession] = useState<PortalSessionPayload | null>(null)
  const [loading, setLoading] = useState(true)
  const [selecting, setSelecting] = useState<number | null>(null)

  useEffect(() => {
    let cancelled = false
    portalApi.session()
      .then((payload) => {
        if (cancelled) return
        setSession(payload)
        setLoading(false)
      })
      .catch(() => {
        if (cancelled) return
        navigate('/portal/login', { replace: true })
      })
    return () => { cancelled = true }
  }, [navigate])

  const choose = async (option: PortalTenantOption) => {
    setSelecting(option.id)
    try {
      const session = await portalApi.selectTenant(option.id)
      if (session.session_token) {
        saveCurrentAccount(session.user.id, session.user.username, session.session_token)
      }
      navigate('/', { replace: true })
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:selectTenant.failed'))
      setSelecting(null)
    }
  }

  if (loading) {
    return <main className="flex min-h-screen items-center justify-center"><Spin /></main>
  }
  const tenants = session?.tenants ?? []
  return (
    <main className="flex min-h-screen items-center justify-center bg-[var(--colorBgLayout,#f5f5f5)] px-4">
      <Card className="w-full max-w-lg" title={t('portal:selectTenant.title')} data-testid="select-tenant-card">
        <p className="mb-4 text-sm text-[var(--colorTextSecondary,#666)]">{t('portal:selectTenant.subtitle')}</p>
        <div className="flex flex-col gap-2">
          {tenants.map((option) => (
            <Button
              key={option.id}
              block
              className="flex items-center justify-between text-left"
              loading={selecting === option.id}
              onClick={() => void choose(option)}
            >
              <span className="font-medium">{option.display_name}</span>
              <Tag color={option.role === 'tenant_admin' ? 'blue' : 'default'}>
                {option.role === 'tenant_admin' ? t('portal:selectTenant.roleAdmin') : t('portal:selectTenant.roleMember')}
              </Tag>
            </Button>
          ))}
          {tenants.length === 0 && (
            <p className="text-sm text-[var(--colorTextSecondary,#666)]">{t('portal:selectTenant.empty')}</p>
          )}
        </div>
        <div className="mt-4">
          <Button type="link" onClick={() => void portalApi.logout().then(() => navigate('/portal/login'))}>{t('portal:selectTenant.logout')}</Button>
        </div>
      </Card>
    </main>
  )
}
