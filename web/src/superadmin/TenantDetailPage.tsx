import { Button, Form, Input, Modal, Popconfirm, Space, Table, Typography } from 'antd'
import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import {
  portalApi,
  type PortalInviteCodeRecord,
  type PortalMember,
  type PortalRunnerAssignment,
} from '../api/portal'
import { PageHeading } from '../components/PageHeading'
import { StatusTag } from '../components/StatusTag'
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
    <div className="panel-stack">
      <PageHeading eyebrow={t('superadmin:detail.title')} title={t('superadmin:detail.title')} />
      <div className="table-toolbar table-toolbar--start">
        <Button onClick={() => navigate('/super-admin/tenants')}>{t('superadmin:detail.back')}</Button>
      </div>
      <section className="surface-panel">
        <div className="panel-heading panel-heading--compact">
          <div><h2>{t('superadmin:detail.provisionTitle')}</h2></div>
        </div>
        <Space>
          <Input
            placeholder={t('superadmin:detail.usernamePlaceholder')}
            value={username}
            onChange={(event) => setUsername(event.target.value)}
            style={{ width: 240 }}
          />
          <Button type="primary" loading={provisioning} onClick={() => void provision()}>{t('superadmin:detail.provision')}</Button>
        </Space>
        <p className="mt-2 text-sm text-muted">
          {t('superadmin:detail.provisionHint')}
        </p>
      </section>
      <section className="surface-panel table-panel">
        <div className="panel-heading panel-heading--compact">
          <div><h2>{t('superadmin:detail.members')}</h2></div>
        </div>
        <Table<PortalMember>
          rowKey="user_id"
          size="small"
          className="admin-table"
          tableLayout="fixed"
          scroll={{ x: 720 }}
          dataSource={members}
          pagination={false}
          columns={[
            { title: t('superadmin:detail.username'), dataIndex: 'username' },
            {
              title: t('superadmin:detail.role'),
              dataIndex: 'role',
              width: 140,
              render: (role: string) => (
                <StatusTag
                  status={role}
                  label={role === 'tenant_admin' ? t('superadmin:detail.roleAdmin') : t('superadmin:detail.roleMember')}
                />
              ),
            },
            { title: t('superadmin:detail.joined'), dataIndex: 'created_at', width: 180, render: (value: string) => formatDateTime(value, locale) },
            {
              title: t('superadmin:detail.actions'),
              key: 'actions',
              width: 140,
              render: (_, record) =>
                record.role === 'tenant_admin' ? (
                  <Popconfirm title={t('superadmin:detail.resetConfirm')} onConfirm={() => void resetAdminPassword(record.user_id)}>
                    <Button size="small">{t('superadmin:detail.resetPassword')}</Button>
                  </Popconfirm>
                ) : null,
            },
          ]}
        />
      </section>
      <section className="surface-panel table-panel">
        <div className="panel-heading panel-heading--compact">
          <div><h2>{t('superadmin:detail.invites')}</h2></div>
        </div>
        <Table<PortalInviteCodeRecord>
          rowKey="id"
          size="small"
          className="admin-table"
          tableLayout="fixed"
          scroll={{ x: 720 }}
          dataSource={inviteCodes}
          pagination={false}
          columns={[
            { title: t('superadmin:detail.id'), dataIndex: 'id', width: 70 },
            {
              title: t('superadmin:detail.status'),
              key: 'state',
              width: 100,
              render: (_, record) => {
                if (record.revoked_at) return <StatusTag status="revoked" label={t('superadmin:detail.revoked')} />
                if (new Date(record.expires_at).getTime() < Date.now()) return <StatusTag status="expired" label={t('superadmin:detail.expired')} />
                if (record.used_count >= record.max_uses) return <StatusTag status="exhausted" label={t('superadmin:detail.exhausted')} />
                return <StatusTag status="available" label={t('superadmin:detail.available')} />
              },
            },
            { title: t('superadmin:detail.usage'), key: 'usage', width: 150, render: (_, record) => t('superadmin:detail.usageValue', { used: record.used_count, max: record.max_uses }) },
            { title: t('superadmin:detail.expires'), dataIndex: 'expires_at', width: 180, render: (value: string) => formatDateTime(value, locale) },
            {
              title: t('superadmin:detail.actions'),
              key: 'actions',
              width: 100,
              render: (_, record) =>
                record.revoked_at ? null : (
                  <Popconfirm title={t('superadmin:detail.revokeConfirm')} onConfirm={() => void revokeInvite(record.id)}>
                    <Button size="small" danger>{t('superadmin:detail.revoke')}</Button>
                  </Popconfirm>
                ),
            },
          ]}
        />
      </section>
      <section className="surface-panel">
        <div className="panel-heading panel-heading--compact">
          <div><h2>{t('superadmin:detail.runners')}</h2></div>
          <Button onClick={() => void saveRunners()}>{t('superadmin:detail.save')}</Button>
        </div>
        <p className="mb-2 text-sm text-muted">{t('superadmin:detail.runnerHint')}</p>
        <Input.TextArea rows={4} value={runnerDraft} onChange={(event) => setRunnerDraft(event.target.value)} />
      </section>

      <Modal open={provisioned !== null} title={t('superadmin:detail.provisionedTitle')} footer={null} onCancel={() => setProvisioned(null)}>
        {provisioned && (
          <div>
            <p>{t('superadmin:detail.provisionedBody', { username: provisioned.username })}</p>
            <Typography.Paragraph copyable code style={{ fontSize: 18 }}>{provisioned.initialPassword}</Typography.Paragraph>
            {provisioned.initialPassword === '' && <p>{t('superadmin:detail.existingAccount')}</p>}
          </div>
        )}
      </Modal>
    </div>
  )
}
