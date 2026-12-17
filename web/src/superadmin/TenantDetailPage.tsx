import { Button, Card, Col, Form, Input, Modal, Popconfirm, Row, Space, Table, Tag, Typography } from 'antd'
import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import {
  portalApi,
  type PortalInviteCodeRecord,
  type PortalMember,
  type PortalRunnerAssignment,
} from '../api/portal'
import { uiText, useAppLocale } from '../i18n'
import { formatDateTime } from '../i18n/format'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

// TenantDetailPage 是超管视角的组织详情：管理员开通与密码重置、成员与邀请码
// 查看、runner 静态指派（Phase 1 形态）。
export function TenantDetailPage() {
  const tenantId = Number(useParams<'id'>().id)
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [members, setMembers] = useState<PortalMember[]>([])
  const [inviteCodes, setInviteCodes] = useState<PortalInviteCodeRecord[]>([])
  const [assignments, setAssignments] = useState<PortalRunnerAssignment[]>([])
  const [provisioning, setProvisioning] = useState(false)
  const [provisioned, setProvisioned] = useState<{ username: string; initialPassword: string } | null>(null)
  const [runnerDraft, setRunnerDraft] = useState('')
  const [username, setUsername] = useState('')

  const reload = useCallback(async () => {
    const [memberPayload, invitePayload, runnerPayload] = await Promise.all([
      portalApi.superListTenantMembers(tenantId),
      portalApi.superListInviteCodes(tenantId),
      portalApi.superListRunnerAssignments(tenantId),
    ])
    setMembers(memberPayload.members)
    setInviteCodes(invitePayload.invite_codes)
    setAssignments(runnerPayload.runner_assignments)
    setRunnerDraft(runnerPayload.runner_assignments.map((item) => item.endpoint_url).join('\n'))
  }, [tenantId])

  useEffect(() => {
    reload().catch((reason: unknown) => {
      feedback.message.error(displayRequestError(reason, 'superadmin:detail.loadFailed'))
    })
  }, [reload])

  const provision = async () => {
    if (!username.trim()) {
      feedback.message.warning(t('superadmin:detail.usernameRequired'))
      return
    }
    setProvisioning(true)
    try {
      const payload = await portalApi.superProvisionAdmin(tenantId, username.trim())
      setProvisioned({ username: payload.username, initialPassword: payload.initial_password ?? '' })
      setUsername('')
      await reload()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:detail.provisionFailed'))
    } finally {
      setProvisioning(false)
    }
  }

  const resetAdminPassword = async (userId: number) => {
    try {
      const payload = await portalApi.superResetAdminPassword(tenantId, userId)
      feedback.modal.info({
        title: t('superadmin:detail.resetTitle'),
        content: <Typography.Paragraph copyable code>{payload.initial_password}</Typography.Paragraph>,
      })
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:detail.resetFailed'))
    }
  }

  const revokeInvite = async (codeId: number) => {
    try {
      await portalApi.superRevokeInviteCode(tenantId, codeId)
      feedback.message.success(uiText('superadmin:detail.inviteRevoked'))
      await reload()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:detail.revokeFailed'))
    }
  }

  const saveRunners = async () => {
    const endpoints = runnerDraft.split('\n').map((line) => line.trim()).filter(Boolean)
    try {
      await portalApi.superReplaceRunnerAssignments(tenantId, endpoints)
      feedback.message.success(uiText('superadmin:detail.runnersSaved'))
      await reload()
    } catch (reason) {
      feedback.message.error(displayRequestError(reason, 'superadmin:detail.saveFailed'))
    }
  }

  return (
    <Row gutter={[12, 12]}>
      <Col span={24}>
        <Button onClick={() => navigate('/super-admin/tenants')}>{t('superadmin:detail.back')}</Button>
      </Col>
      <Col span={24}>
        <Card title={t('superadmin:detail.provisionTitle')}>
          <Space>
            <Input
              placeholder={t('superadmin:detail.usernamePlaceholder')}
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              style={{ width: 240 }}
            />
            <Button type="primary" loading={provisioning} onClick={() => void provision()}>{t('superadmin:detail.provision')}</Button>
          </Space>
          <p className="mt-2 text-sm text-[var(--colorTextSecondary,#666)]">
            {t('superadmin:detail.provisionHint')}
          </p>
        </Card>
      </Col>
      <Col span={24}>
        <Card title={t('superadmin:detail.members')}>
          <Table<PortalMember>
            rowKey="user_id"
            size="small"
            dataSource={members}
            pagination={false}
            columns={[
              { title: t('superadmin:detail.username'), dataIndex: 'username' },
              {
                title: t('superadmin:detail.role'),
                dataIndex: 'role',
                render: (role: string) => (
                  <Tag color={role === 'tenant_admin' ? 'blue' : 'default'}>
                    {role === 'tenant_admin' ? t('superadmin:detail.roleAdmin') : t('superadmin:detail.roleMember')}
                  </Tag>
                ),
              },
              { title: t('superadmin:detail.joined'), dataIndex: 'created_at', render: (value: string) => formatDateTime(value, locale) },
              {
                title: t('superadmin:detail.actions'),
                key: 'actions',
                render: (_, record) =>
                  record.role === 'tenant_admin' ? (
                    <Popconfirm title={t('superadmin:detail.resetConfirm')} onConfirm={() => void resetAdminPassword(record.user_id)}>
                      <Button size="small">{t('superadmin:detail.resetPassword')}</Button>
                    </Popconfirm>
                  ) : null,
              },
            ]}
          />
        </Card>
      </Col>
      <Col span={24}>
        <Card title={t('superadmin:detail.invites')}>
          <Table<PortalInviteCodeRecord>
            rowKey="id"
            size="small"
            dataSource={inviteCodes}
            pagination={false}
            columns={[
              { title: t('superadmin:detail.id'), dataIndex: 'id' },
              {
                title: t('superadmin:detail.status'),
                key: 'state',
                render: (_, record) => {
                  if (record.revoked_at) return <Tag color="red">{t('superadmin:detail.revoked')}</Tag>
                  if (new Date(record.expires_at).getTime() < Date.now()) return <Tag color="orange">{t('superadmin:detail.expired')}</Tag>
                  if (record.used_count >= record.max_uses) return <Tag color="orange">{t('superadmin:detail.exhausted')}</Tag>
                  return <Tag color="green">{t('superadmin:detail.available')}</Tag>
                },
              },
              { title: t('superadmin:detail.usage'), key: 'usage', render: (_, record) => t('superadmin:detail.usageValue', { used: record.used_count, max: record.max_uses }) },
              { title: t('superadmin:detail.expires'), dataIndex: 'expires_at', render: (value: string) => formatDateTime(value, locale) },
              {
                title: t('superadmin:detail.actions'),
                key: 'actions',
                render: (_, record) =>
                  record.revoked_at ? null : (
                    <Popconfirm title={t('superadmin:detail.revokeConfirm')} onConfirm={() => void revokeInvite(record.id)}>
                      <Button size="small" danger>{t('superadmin:detail.revoke')}</Button>
                    </Popconfirm>
                  ),
              },
            ]}
          />
        </Card>
      </Col>
      <Col span={24}>
        <Card title={t('superadmin:detail.runners')} extra={<Button onClick={() => void saveRunners()}>{t('superadmin:detail.save')}</Button>}>
          <p className="mb-2 text-sm text-[var(--colorTextSecondary,#666)]">{t('superadmin:detail.runnerHint')}</p>
          <Input.TextArea rows={4} value={runnerDraft} onChange={(event) => setRunnerDraft(event.target.value)} />
        </Card>
      </Col>

      <Modal open={provisioned !== null} title={t('superadmin:detail.provisionedTitle')} footer={null} onCancel={() => setProvisioned(null)}>
        {provisioned && (
          <div>
            <p>{t('superadmin:detail.provisionedBody', { username: provisioned.username })}</p>
            <Typography.Paragraph copyable code style={{ fontSize: 18 }}>{provisioned.initialPassword}</Typography.Paragraph>
            {provisioned.initialPassword === '' && <p>{t('superadmin:detail.existingAccount')}</p>}
          </div>
        )}
      </Modal>
    </Row>
  )
}
