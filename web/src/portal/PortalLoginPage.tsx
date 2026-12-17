import { LockOutlined } from '@ant-design/icons'
import { Alert, Button, Form, Input, message } from 'antd'
import { Link, useNavigate } from 'react-router-dom'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { workspaceLandingPath } from '../app/workspaceSession'
import { portalApi } from '../api/portal'
import { saveCurrentAccount } from '../app/accountRegistry'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

interface LoginValues {
  username: string
  password: string
}

export function navigatePathForScope(scope: { kind: string }, mustChangePassword: boolean, supportActive = false): string {
  return workspaceLandingPath({
    user: { id: 0, username: '', role: '', must_change_password: mustChangePassword },
    scope: { kind: scope.kind as 'super_admin' | 'tenant' | 'unscoped' },
    support: supportActive ? { active: true, reason: '' } : undefined,
  })
}

export function PortalLoginPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [submitting, setSubmitting] = useState(false)

  const submit = async (values: LoginValues) => {
    setSubmitting(true)
    try {
      const session = await portalApi.login(values.username, values.password)
      if (session.session_token) {
        saveCurrentAccount(session.user.id, session.user.username, session.session_token)
      }
      navigate(navigatePathForScope(session.scope, session.user.must_change_password), { replace: true })
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:login.failed'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-[var(--colorBgLayout,#f5f5f5)] px-4">
      <section className="w-full max-w-md rounded-lg bg-[var(--colorBgContainer,#fff)] p-8 shadow-sm">
        <div className="mb-6">
          <span className="text-xs tracking-widest text-[var(--colorTextTertiary,#999)]">{t('portal:login.eyebrow')}</span>
          <h1 className="mt-1 text-2xl font-semibold">{t('portal:login.title')}</h1>
          <p className="mt-1 text-sm text-[var(--colorTextSecondary,#666)]">{t('portal:login.subtitle')}</p>
        </div>
        <Form<LoginValues> layout="vertical" requiredMark={false} onFinish={(values) => void submit(values)}>
          <Form.Item label={t('portal:login.username')} name="username" rules={[{ required: true, message: t('portal:login.enterUsername') }]}>
            <Input autoFocus autoComplete="username" placeholder={t('portal:login.enterUsername')} />
          </Form.Item>
          <Form.Item label={t('portal:login.password')} name="password" rules={[{ required: true, message: t('portal:login.enterPassword') }]}>
            <Input.Password prefix={<LockOutlined />} autoComplete="current-password" placeholder={t('portal:login.enterPassword')} />
          </Form.Item>
          <Button type="primary" htmlType="submit" block loading={submitting}>{t('portal:login.submit')}</Button>
        </Form>
        <div className="mt-4 flex items-center justify-between text-sm">
          <Link to="/portal/register">{t('portal:login.register')}</Link>
        </div>
        <Alert className="mt-4" type="info" showIcon message={t('portal:login.inviteHint')} />
      </section>
    </main>
  )
}
