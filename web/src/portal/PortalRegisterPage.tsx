import { Button, Form, Input, message } from 'antd'
import { Link, useNavigate } from 'react-router-dom'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { portalApi } from '../api/portal'
import { saveCurrentAccount } from '../app/accountRegistry'
import { displayRequestError } from '../i18n/requestError'
import { navigatePathForScope } from './PortalLoginPage'
import { feedback } from '../ui/feedback'

interface RegisterValues {
  username: string
  password: string
  inviteCode: string
}

export function PortalRegisterPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [submitting, setSubmitting] = useState(false)

  const submit = async (values: RegisterValues) => {
    setSubmitting(true)
    try {
      const session = await portalApi.register(values.username, values.password, values.inviteCode)
      if (session.session_token) {
        saveCurrentAccount(session.user.id, session.user.username, session.session_token)
      }
      navigate(navigatePathForScope(session.scope, session.user.must_change_password), { replace: true })
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:register.failed'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-[var(--colorBgLayout,#f5f5f5)] px-4">
      <section className="w-full max-w-md rounded-lg bg-[var(--colorBgContainer,#fff)] p-8 shadow-sm">
        <div className="mb-6">
          <span className="text-xs tracking-widest text-[var(--colorTextTertiary,#999)]">{t('portal:register.eyebrow')}</span>
          <h1 className="mt-1 text-2xl font-semibold">{t('portal:register.title')}</h1>
          <p className="mt-1 text-sm text-[var(--colorTextSecondary,#666)]">{t('portal:register.subtitle')}</p>
        </div>
        <Form<RegisterValues> layout="vertical" requiredMark={false} onFinish={(values) => void submit(values)}>
          <Form.Item
            label={t('portal:register.username')}
            name="username"
            rules={[
              { required: true, message: t('portal:register.enterUsername') },
              { pattern: /^[a-z0-9_-]{3,32}$/, message: t('portal:register.usernameRule') },
            ]}
          >
            <Input autoFocus autoComplete="username" placeholder={t('portal:register.usernamePlaceholder')} />
          </Form.Item>
          <Form.Item
            label={t('portal:register.password')}
            name="password"
            rules={[
              { required: true, message: t('portal:register.enterPassword') },
              { min: 8, message: t('portal:register.passwordRule') },
            ]}
          >
            <Input.Password autoComplete="new-password" placeholder={t('portal:register.passwordPlaceholder')} />
          </Form.Item>
          <Form.Item label={t('portal:register.inviteCode')} name="inviteCode" rules={[{ required: true, message: t('portal:register.enterInviteCode') }]}>
            <Input placeholder={t('portal:register.invitePlaceholder')} />
          </Form.Item>
          <Button type="primary" htmlType="submit" block loading={submitting}>{t('portal:register.submit')}</Button>
        </Form>
        <div className="mt-4 text-sm">
          <Link to="/portal/login">{t('portal:register.back')}</Link>
        </div>
      </section>
    </main>
  )
}
