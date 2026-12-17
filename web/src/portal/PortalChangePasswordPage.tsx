import { Button, Card, Form, Input, message } from 'antd'
import { useNavigate } from 'react-router-dom'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { portalApi } from '../api/portal'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

interface ChangePasswordValues {
  currentPassword: string
  newPassword: string
  confirmPassword: string
}

// PortalChangePasswordPage 承接首登强制改密与主动改密；控制面在改密成功后
// 吊销全部会话，因此完成后回到登录页。
export function PortalChangePasswordPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [submitting, setSubmitting] = useState(false)

  const submit = async (values: ChangePasswordValues) => {
    setSubmitting(true)
    try {
      await portalApi.changePassword(values.currentPassword, values.newPassword)
      feedback.message.success(uiText('portal:changePassword.changed'))
      navigate('/portal/login', { replace: true })
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:changePassword.failed'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-[var(--colorBgLayout,#f5f5f5)] px-4">
      <Card className="w-full max-w-md" title={t('portal:changePassword.title')}>
        <p className="mb-4 text-sm text-[var(--colorTextSecondary,#666)]">
          {t('portal:changePassword.subtitle')}
        </p>
        <Form<ChangePasswordValues> layout="vertical" requiredMark={false} onFinish={(values) => void submit(values)}>
          <Form.Item label={t('portal:changePassword.current')} name="currentPassword" rules={[{ required: true, message: t('portal:changePassword.enterCurrent') }]}>
            <Input.Password autoComplete="current-password" placeholder={t('portal:changePassword.enterCurrent')} />
          </Form.Item>
          <Form.Item
            label={t('portal:changePassword.new')}
            name="newPassword"
            rules={[
              { required: true, message: t('portal:changePassword.enterNew') },
              { min: 8, message: t('portal:changePassword.passwordMin') },
            ]}
          >
            <Input.Password autoComplete="new-password" placeholder={t('portal:changePassword.newPlaceholder')} />
          </Form.Item>
          <Form.Item
            label={t('portal:changePassword.confirm')}
            name="confirmPassword"
            dependencies={['newPassword']}
            rules={[
              { required: true, message: t('portal:changePassword.enterConfirm') },
              ({ getFieldValue }) => ({
                validator(_, value) {
                  if (!value || getFieldValue('newPassword') === value) return Promise.resolve()
                  return Promise.reject(new Error(t('portal:changePassword.mismatch')))
                },
              }),
            ]}
          >
            <Input.Password autoComplete="new-password" placeholder={t('portal:changePassword.confirmPlaceholder')} />
          </Form.Item>
          <Button type="primary" htmlType="submit" block loading={submitting}>{t('portal:changePassword.submit')}</Button>
        </Form>
      </Card>
    </main>
  )
}
