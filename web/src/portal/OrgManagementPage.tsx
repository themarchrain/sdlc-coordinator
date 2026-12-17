import { Button, Descriptions, Form, InputNumber, Modal, Popconfirm, Result, Space, Table, Tag, Typography } from 'antd'
import { SettingOutlined } from '@ant-design/icons'
import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { portalApi, type PortalInviteCodeRecord, type PortalMember, type PortalTenant } from '../api/portal'
import { PageHeading } from '../components/PageHeading'
import { formatDateTime } from '../i18n/format'
import { uiText, useAppLocale } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

interface Profile {
  tenant: PortalTenant
  role: string
  support: boolean
}

// OrgManagementPage 是组织内「组织管理」工作台：组织信息、成员列表、
// 邀请码管理与组织配置入口，仅组织管理员（tenant_admin）可用；支持访问
// 中的超管同样可见。
export function OrgManagementPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [profile, setProfile] = useState<Profile | null>(null)
  const [members, setMembers] = useState<PortalMember[]>([])
  const [inviteCodes, setInviteCodes] = useState<PortalInviteCodeRecord[]>([])
  const [loading, setLoading] = useState(true)
  const [issuing, setIssuing] = useState(false)
  const [issuedCode, setIssuedCode] = useState<string | null>(null)

  const reload = useCallback(async () => {
    const profilePayload = await portalApi.tenantProfile()
    setProfile(profilePayload)
    if (profilePayload.role === 'tenant_admin' || profilePayload.support) {
      const [memberPayload, invitePayload] = await Promise.all([
        portalApi.listMembers(),
        portalApi.listInviteCodes(),
      ])
      setMembers(memberPayload.members)
      setInviteCodes(invitePayload.invite_codes)
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    reload().catch((reason: unknown) => {
      feedback.message.error(displayRequestError(reason, 'portal:org.loadFailed'))
      setLoading(false)
    })
  }, [reload])

  const issue = async (values?: { expiresInHours?: number; maxUses?: number }) => {
    setIssuing(true)
    try {
      const payload = await portalApi.createInviteCode(values?.expiresInHours, values?.maxUses)
      setIssuedCode(payload.code)
      await portalApi.listInviteCodes().then((next) => setInviteCodes(next.invite_codes))
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:org.issueFailed'))
    } finally {
      setIssuing(false)
    }
  }

  const revoke = async (codeId: number) => {
    try {
      await portalApi.revokeInviteCode(codeId)
      feedback.message.success(uiText('portal:org.revokedMessage'))
      const next = await portalApi.listInviteCodes()
      setInviteCodes(next.invite_codes)
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:org.revokeFailed'))
    }
  }

  const removeMember = async (userId: number) => {
    try {
      await portalApi.removeMember(userId)
      feedback.message.success(uiText('portal:org.memberRemoved'))
      const next = await portalApi.listMembers()
      setMembers(next.members)
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:org.removeFailed'))
    }
  }

  const resetPassword = async (userId: number) => {
    try {
      const payload = await portalApi.resetMemberPassword(userId)
      feedback.modal.info({
        title: t('portal:org.resetTitle'),
        content: (
          <div>
            <p>{t('portal:org.resetBody')}</p>
            <Typography.Paragraph copyable code>{payload.initial_password}</Typography.Paragraph>
          </div>
        ),
      })
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'portal:org.resetFailed'))
    }
  }

  if (loading) return null
  if (!profile) return null
  const isAdmin = profile.role === 'tenant_admin' || profile.support
  if (!isAdmin) {
    return (
      <Result
        status="403"
        title={t('portal:org.forbiddenTitle')}
        subTitle={t('portal:org.forbiddenBody')}
      />
    )
  }

  return (
    <div className="org-page">
      <PageHeading
        eyebrow={t('portal:org.eyebrow')}
        title={profile.tenant.display_name}
        action={<Button type="primary" icon={<SettingOutlined />} onClick={() => navigate('/org/settings')}>{t('portal:org.config')}</Button>}
      />
      <section className="surface-panel">
        <Descriptions title={t('portal:org.infoTitle')} size="small" column={3}>
          <Descriptions.Item label={t('portal:org.slug')}>{profile.tenant.slug}</Descriptions.Item>
          <Descriptions.Item label={t('portal:org.status')}>
            <Tag color={profile.tenant.status === 'active' ? 'green' : 'red'}>
              {profile.tenant.status === 'active' ? t('portal:org.active') : t('portal:org.disabled')}
            </Tag>
          </Descriptions.Item>
          <Descriptions.Item label={t('portal:org.myRole')}>
            {profile.support ? t('portal:org.supportRole') : t('portal:org.roleAdmin')}
          </Descriptions.Item>
        </Descriptions>
      </section>

      <section className="surface-panel" data-testid="members-card">
        <h3>{t('portal:org.members')}</h3>
        <Table<PortalMember>
          rowKey="user_id"
          size="small"
          dataSource={members}
          pagination={false}
          columns={[
            { title: t('portal:org.username'), dataIndex: 'username' },
            {
              title: t('portal:org.role'),
              dataIndex: 'role',
              render: (role: string) => (
                <Tag color={role === 'tenant_admin' ? 'blue' : 'default'}>
                  {role === 'tenant_admin' ? t('portal:org.roleAdmin') : t('portal:org.roleMember')}
                </Tag>
              ),
            },
            { title: t('portal:org.joined'), dataIndex: 'created_at', render: (value: string) => formatDateTime(value, locale) },
            {
              title: t('portal:org.actions'),
              key: 'actions',
              render: (_, record) => (
                <Space>
                  {record.role === 'member' && (
                    <Button size="small" onClick={() => void resetPassword(record.user_id)}>{t('portal:org.resetPassword')}</Button>
                  )}
                  <Popconfirm
                    title={t('portal:org.removeConfirm')}
                    onConfirm={() => void removeMember(record.user_id)}
                  >
                    <Button size="small" danger>{t('portal:org.remove')}</Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
      </section>

      <section className="surface-panel">
        <div className="configuration-inline-title">
          <h3>{t('portal:org.inviteTitle')}</h3>
          <Button type="primary" loading={issuing} onClick={() => void issue()}>{t('portal:org.issue')}</Button>
        </div>
        <Table<PortalInviteCodeRecord>
          rowKey="id"
          size="small"
          dataSource={inviteCodes}
          pagination={false}
          columns={[
            { title: t('portal:org.id'), dataIndex: 'id' },
            {
              title: t('portal:org.status'),
              key: 'state',
              render: (_, record) => {
                if (record.revoked_at) return <Tag color="red">{t('portal:org.revoked')}</Tag>
                if (new Date(record.expires_at).getTime() < Date.now()) return <Tag color="orange">{t('portal:org.expired')}</Tag>
                if (record.used_count >= record.max_uses) return <Tag color="orange">{t('portal:org.exhausted')}</Tag>
                return <Tag color="green">{t('portal:org.available')}</Tag>
              },
            },
            {
              title: t('portal:org.usage'),
              key: 'usage',
              render: (_, record) => t('portal:org.usageValue', { used: record.used_count, max: record.max_uses }),
            },
            { title: t('portal:org.expiresAt'), dataIndex: 'expires_at', render: (value: string) => formatDateTime(value, locale) },
            { title: t('portal:org.issuedAt'), dataIndex: 'created_at', render: (value: string) => formatDateTime(value, locale) },
            {
              title: t('portal:org.actions'),
              key: 'actions',
              render: (_, record) =>
                record.revoked_at ? null : (
                  <Popconfirm title={t('portal:org.revokeConfirm')} onConfirm={() => void revoke(record.id)}>
                    <Button size="small" danger>{t('portal:org.revoke')}</Button>
                  </Popconfirm>
                ),
            },
          ]}
        />
        <Form
          layout="inline"
          className="org-invite-form"
          onFinish={(values: { expiresInHours?: number; maxUses?: number }) => void issue(values)}
        >
          <Form.Item name="expiresInHours" label={t('portal:org.expiresLabel')} initialValue={72}>
            <InputNumber min={1} max={720} style={{ width: 120 }} />
          </Form.Item>
          <Form.Item name="maxUses" label={t('portal:org.maxUses')} initialValue={10}>
            <InputNumber min={1} max={1000} style={{ width: 120 }} />
          </Form.Item>
          <Button htmlType="submit" loading={issuing}>{t('portal:org.generateWithParams')}</Button>
        </Form>
      </section>

      <Modal
        open={issuedCode !== null}
        title={t('portal:org.issuedTitle')}
        okText={t('portal:org.saved')}
        cancelText={null}
        onOk={() => setIssuedCode(null)}
        onClose={() => setIssuedCode(null)}
      >
        <p>{t('portal:org.copyNow')}</p>
        <Typography.Paragraph copyable code style={{ fontSize: 18 }}>{issuedCode}</Typography.Paragraph>
      </Modal>
    </div>
  )
}
