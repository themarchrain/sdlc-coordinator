import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Checkbox, Form, Input, InputNumber, Modal, Select, Space, Switch, Table, Tag } from 'antd'
import { PlusOutlined } from '@ant-design/icons'

import { adminApi } from '../api/client'
import type { RegisteredRepository, RepositoryCreateInput, RepositoryPatchInput } from '../api/types'
import { ErrorState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { StatusTag } from '../components/StatusTag'
import { TermHint } from '../components/TermHint'
import { useReviewTemplatesEnabled } from '../app/configurationStatus'
import { useRemote } from '../hooks/useRemote'
import { uiText } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'

export function RepositoriesPage() {
  const { t } = useTranslation()
  const repositories = useRemote(() => adminApi.listRepositories(), [])
  const reviewTemplatesEnabled = useReviewTemplatesEnabled()
  const templates = useRemote(() => adminApi.listReviewTemplates(), [reviewTemplatesEnabled], reviewTemplatesEnabled)
  const templatesByID = useMemo(() => new Map((templates.data?.items ?? []).map((template) => [template.template_id, template])), [templates.data])
  const [editing, setEditing] = useState<RegisteredRepository | 'new'>()
  const [busyID, setBusyID] = useState<string>()

  const enable = async (repo: RegisteredRepository) => {
    setBusyID(repo.repository_id)
    try {
      const response = await adminApi.enableRepository(repo.repository_id)
      const created = response.label_sync?.created ?? []
      const existing = response.label_sync?.existing ?? []
      const separator = uiText('integrations:repositories.labelListSeparator')
      const createdNames = created.join(separator)
      if (created.length > 0 && existing.length === 0) {
        feedback.message.success(uiText('integrations:repositories.enabledLabelsCreated', { createdCount: created.length, createdNames }))
      } else if (created.length > 0 && existing.length > 0) {
        feedback.message.success(uiText('integrations:repositories.enabledLabelsCreatedWithExisting', {
          createdCount: created.length,
          createdNames,
          existingCount: existing.length,
        }))
      } else if (created.length === 0 && existing.length > 0) {
        feedback.message.success(uiText('integrations:repositories.enabledLabelsExisting'))
      } else {
        feedback.message.success(uiText('integrations:repositories.enabled'))
      }
      repositories.reload()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:repositories.enableFailed'))
    } finally {
      setBusyID(undefined)
    }
  }

  const disable = async (repo: RegisteredRepository) => {
    setBusyID(repo.repository_id)
    try {
      await adminApi.disableRepository(repo.repository_id)
      feedback.message.success(uiText('integrations:repositories.disabled'))
      repositories.reload()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:repositories.disableFailed'))
    } finally {
      setBusyID(undefined)
    }
  }

  const confirmDisable = (repo: RegisteredRepository) => {
    feedback.modal.confirm({ title: t('integrations:repositories.disableTitle'), content: t('integrations:repositories.disableBody'), okText: t('integrations:repositories.disableOk'), cancelText: t('integrations:repositories.cancel'), onOk: () => disable(repo) })
  }

  return (
    <div>
      <PageHeading eyebrow={t('integrations:repositories.headingEyebrow')} title={t('integrations:repositories.headingTitle')} action={<Button type="primary" icon={<PlusOutlined />} onClick={() => setEditing('new')}>{t('integrations:repositories.create')}</Button>} />
      <section className="surface-panel table-panel">
        {repositories.error && !repositories.data ? <ErrorState error={repositories.error} onRetry={repositories.reload} /> : (
          <>
            {repositories.error ? <div className="mb-3"><ErrorState error={repositories.error} onRetry={repositories.reload} /></div> : null}
            <Table<RegisteredRepository>
            className="admin-table admin-table--wide"
            rowKey="repository_id"
            size="middle"
            tableLayout="fixed"
            scroll={{ x: 1300 }}
            pagination={false}
            loading={repositories.loading}
            dataSource={repositories.data?.items ?? []}
            columns={[
              { title: t('integrations:repositories.columnRepo'), width: 280, render: (_, row) => <div><strong>{row.display_name}</strong><small className="table-secondary mono">{row.path_with_namespace}</small></div> },
              { title: t('integrations:repositories.columnProvider'), width: 200, render: (_, row) => <div><Tag>{row.provider.toUpperCase()}</Tag><small className="table-secondary mono">{row.base_url}</small></div> },
              { title: t('integrations:repositories.columnStatus'), dataIndex: 'status', width: 130, render: (value: string) => <StatusTag status={value} /> },
              { title: t('integrations:repositories.columnToken'), dataIndex: 'token_configured', width: 110, render: (value: boolean) => value ? t('integrations:repositories.configured') : t('integrations:repositories.notConfigured') },
              { title: t('integrations:repositories.columnWebhookSecret'), dataIndex: 'webhook_secret_configured', width: 140, render: (value: boolean) => value ? t('integrations:repositories.configured') : t('integrations:repositories.notConfigured') },
              { title: t('integrations:repositories.columnReviewTemplate'), width: 220, render: (_, row) => {
                if (!row.review_template_id) return <span className="muted-copy">{t('integrations:repositories.notMounted')}</span>
                if (!reviewTemplatesEnabled) return <Tag>{t('integrations:repositories.mountedDisabled')}</Tag>
                const template = templatesByID.get(row.review_template_id)
                if (!template) {
                  if (templates.loading) return <span className="muted-copy">{t('integrations:repositories.loading')}</span>
                  if (templates.error) return <Tag color="warning">{t('integrations:repositories.loadFailed')}</Tag>
                  return <Tag color="error">{t('integrations:repositories.mountInvalid')}</Tag>
                }
                return <Space size={4} wrap>
                  <Tag color={template.status === 'archived' ? 'warning' : 'blue'}>{template.name} · v{template.current_revision}</Tag>
                  {template.status === 'archived' ? <Tag color="warning">{t('integrations:repositories.archived')}</Tag> : null}
                </Space>
              } },
              { title: t('integrations:repositories.columnIssueLabels'), dataIndex: 'codehost_issue_labels', width: 200, ellipsis: true, render: (values?: string[]) => values?.length ? <Space size={4} wrap>{values.map((value) => <Tag key={value}>{value}</Tag>)}</Space> : '—' },
              { title: t('integrations:repositories.columnActions'), width: 160, render: (_, row) => {
                const enabled = row.status !== 'disabled' && row.status !== 'configuring'
                return <Space wrap>
                  <Switch
                    checked={enabled}
                    checkedChildren={t('integrations:repositories.enable')}
                    unCheckedChildren={t('integrations:repositories.disable')}
                    aria-label={t('integrations:repositories.toggleAria', { action: enabled ? t('integrations:repositories.disable') : t('integrations:repositories.enable'), name: row.display_name })}
                    loading={busyID === row.repository_id}
                    onChange={(checked) => {
                      if (checked) {
                        void enable(row)
                        return
                      }
                      confirmDisable(row)
                    }}
                  />
                  <Button aria-label={t('integrations:repositories.editRepoAria')} onClick={() => setEditing(row)}>{t('integrations:repositories.edit')}</Button>
                </Space>
              } },
              { title: t('integrations:repositories.columnLastError'), dataIndex: 'last_configuration_error', width: 260, ellipsis: true, render: (value: string) => <span className={value ? 'error-copy' : 'muted-copy'}>{value || '—'}</span> },
            ]}
            />
          </>
        )}
      </section>
      {editing ? <RepositoryForm repository={editing} onClose={() => setEditing(undefined)} onSaved={() => { setEditing(undefined); repositories.reload() }} /> : null}
    </div>
  )
}

function SecretConfiguredLabel({ label, configured, optional = false }: { label: string; configured: boolean; optional?: boolean }) {
  const { t } = useTranslation()
  return (
    <Space size={4}>
      <span>{label}{optional ? t('integrations:repositories.optional') : ''}</span>
      {configured ? <Tag color="success">{t('integrations:repositories.configured')}</Tag> : null}
    </Space>
  )
}

const platformOptions = [
  { value: 'gitlab', label: 'GitLab' },
  { value: 'gitea', label: 'Gitea' },
  { value: 'github', label: 'GitHub' },
]

const platformBaseURLPlaceholder: Record<string, string> = {
  gitlab: 'https://gitlab.example.com',
  gitea: 'https://gitea.example.com',
  github: 'https://github.example.com',
}

async function validateBaseURL(_rule: unknown, value: string) {
  if (!value) {
    return
  }
  try {
    const parsed = new URL(value)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      throw new Error('protocol')
    }
  } catch {
    throw new Error(uiText('integrations:repositories.baseUrlInvalid'))
  }
}

function RepositoryForm({ repository, onClose, onSaved }: { repository: RegisteredRepository | 'new'; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation()
  const [form] = Form.useForm<RepositoryCreateInput & { tester_enabled: boolean }>()
  const [saving, setSaving] = useState(false)
  const [retentionInputInvalid, setRetentionInputInvalid] = useState(false)
  const creating = repository === 'new'
  const configuration = useRemote(() => adminApi.tenantConfiguration(), [])
  const reviewTemplatesEnabled = useReviewTemplatesEnabled()
  const templates = useRemote(() => adminApi.listReviewTemplates(), [reviewTemplatesEnabled], reviewTemplatesEnabled)
  const currentMount = creating ? '' : (repository.review_template_id ?? '')
  const archivedMount = templates.data?.items.some((template) => template.template_id === currentMount && template.status === 'archived') ?? false
  const templateOptions = useMemo(() => {
    const options = [{ value: '', label: t('integrations:repositories.noMount') }]
    for (const template of templates.data?.items ?? []) {
      if (template.status === 'archived' && template.template_id !== currentMount) continue
      const source = template.source === 'builtin' ? t('integrations:repositories.builtin') : ''
      const archived = template.status === 'archived' ? t('integrations:repositories.archivedSuffix') : ''
      options.push({ value: template.template_id, label: `${template.name} · v${template.current_revision}${source}${archived}` })
    }
    if (currentMount && !options.some((option) => option.value === currentMount)) {
      options.push({ value: currentMount, label: t('integrations:repositories.currentMountUnknown') })
    }
    return options
  }, [templates.data, currentMount, t])
  const provider = Form.useWatch('provider', form) || 'gitlab'
  const testerEnabled = Form.useWatch('tester_enabled', form) ?? (creating ? true : !repository.tester_disabled)
  const retentionValue = Form.useWatch('artifact_retention_hours', form)
  let retentionDaysHint = ''
  if (typeof retentionValue === 'number' && Number.isInteger(retentionValue) && retentionValue >= 24 && retentionValue <= 2160) {
    const days = retentionValue / 24
    retentionDaysHint = Number.isInteger(days)
      ? t('integrations:repositories.retentionDaysHint', { hours: retentionValue, days })
      : t('integrations:repositories.retentionDaysApproxHint', { hours: retentionValue, days: Number(days.toFixed(1)) })
  }
  const initialValues = creating
    ? { display_name: '', path_with_namespace: '', provider: 'gitlab', base_url: '', token: '', token_scope_attested: false, webhook_secret: '', tester_enabled: true, verify_command: '', artifact_retention_hours: null, git_author_name: '', git_author_email: '', review_template_id: '' }
    : { display_name: repository.display_name, path_with_namespace: repository.path_with_namespace, provider: repository.provider, base_url: repository.base_url, token: '', token_scope_attested: false, webhook_secret: '', tester_enabled: !repository.tester_disabled, verify_command: repository.verify_command ?? '', artifact_retention_hours: repository.artifact_retention_hours ?? null, git_author_name: repository.git_author_name ?? '', git_author_email: repository.git_author_email ?? '', review_template_id: currentMount }

  // 组织段 codehost 配置作为注册表单默认值:仅创建时注入,运行时不再消费。
  useEffect(() => {
    if (creating && configuration.data?.config?.codehost) {
      form.setFieldsValue({
        provider: configuration.data.config.codehost.provider,
        base_url: configuration.data.config.codehost.base_url,
      })
    }
  }, [creating, configuration.data, form])

  const save = async () => {
    const values = await form.validateFields()
    setSaving(true)
    try {
      if (creating) {
        const { tester_enabled, artifact_retention_hours, ...fields } = values
        const input: RepositoryCreateInput = { ...fields, tester_disabled: !tester_enabled }
        if (!tester_enabled) {
          delete input.verify_command
        }
        if (artifact_retention_hours !== undefined && artifact_retention_hours !== null) {
          input.artifact_retention_hours = artifact_retention_hours
        }
        await adminApi.createRepository(input)
        feedback.message.success(uiText('integrations:repositories.created'))
      } else {
        const patch: RepositoryPatchInput = {
          display_name: values.display_name,
          path_with_namespace: values.path_with_namespace,
          provider: values.provider,
          base_url: values.base_url,
          tester_disabled: !values.tester_enabled,
        }
        if (values.token) {
          patch.token = values.token
          patch.token_scope_attested = values.token_scope_attested
        }
        if (values.webhook_secret) {
          patch.webhook_secret = values.webhook_secret
        }
        if (values.tester_enabled) {
          patch.verify_command = values.verify_command
        }
        const initialRetention = repository.artifact_retention_hours ?? null
        const nextRetention = values.artifact_retention_hours ?? null
        if (nextRetention !== initialRetention) {
          patch.artifact_retention_hours = nextRetention
        }
        patch.git_author_name = values.git_author_name
        patch.git_author_email = values.git_author_email
        const nextMount = values.review_template_id ?? ''
        if (reviewTemplatesEnabled && nextMount !== currentMount) {
          patch.review_template_id = nextMount
        }
        await adminApi.patchRepository(repository.repository_id, patch)
        feedback.message.success(uiText('integrations:repositories.updated'))
      }
      onSaved()
    } catch (error) {
      feedback.message.error(displayRequestError(error, 'integrations:repositories.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal title={creating ? t('integrations:repositories.createTitle') : t('integrations:repositories.editTitle')} open onCancel={onClose} onOk={save} okText={t('integrations:repositories.save')} cancelText={t('integrations:repositories.cancel')} confirmLoading={saving} destroyOnClose width={640}>
      <Form form={form} layout="vertical" preserve={false} initialValues={initialValues}>
        <Form.Item name="display_name" label={t('integrations:repositories.nameLabel')} rules={[{ required: true, message: t('integrations:repositories.nameRequired') }]}><Input /></Form.Item>
        <Form.Item name="provider" label={t('integrations:repositories.providerLabel')} rules={[{ required: true, message: t('integrations:repositories.providerRequired') }]}>
          <Select options={platformOptions} />
        </Form.Item>
        <Form.Item name="base_url" label={t('integrations:repositories.baseUrlLabel')} rules={[{ required: true, message: t('integrations:repositories.baseUrlRequired') }, { validator: validateBaseURL }]}>
          <Input className="mono" placeholder={platformBaseURLPlaceholder[provider] ?? 'https://gitlab.example.com'} />
        </Form.Item>
        <Form.Item name="path_with_namespace" label={t('integrations:repositories.pathLabel')} rules={[{ required: true, message: t('integrations:repositories.pathRequired') }]}><Input className="mono" placeholder="group/repository" /></Form.Item>
        {reviewTemplatesEnabled ? <>
          <Form.Item name="review_template_id" label={<span>{t('integrations:repositories.templateLabel')}<TermHint title={t('integrations:repositories.templateLabel')} content={t('integrations:repositories.templateHint')} /></span>}>
            <Select options={templateOptions} />
          </Form.Item>
          {archivedMount ? <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 16 }}
            message={t('integrations:repositories.archivedWarning')}
            description={t('integrations:repositories.archivedDescription')}
          /> : null}
        </> : null}
        <Form.Item
          name="token"
          label={<SecretConfiguredLabel label={provider === 'gitea' ? t('integrations:repositories.tokenGitea') : t('integrations:repositories.tokenProject')} configured={!creating && repository.token_configured} />}
          rules={creating ? [{ required: true, message: provider === 'gitea' ? t('integrations:repositories.tokenRequiredGitea') : t('integrations:repositories.tokenRequiredProject') }] : undefined}
        >
          <Input.Password autoComplete="new-password" placeholder={creating ? '' : t('integrations:repositories.tokenKeep')} />
        </Form.Item>
        <Form.Item
          name="webhook_secret"
          label={<Space size={4}><SecretConfiguredLabel label={t('integrations:repositories.webhookLabel')} configured={!creating && repository.webhook_secret_configured} /><TermHint title={t('integrations:repositories.webhookLabel')} content={t('integrations:repositories.webhookHint')} /></Space>}
          rules={creating ? [{ required: true, message: t('integrations:repositories.webhookRequired') }] : undefined}
        >
          <Input.Password autoComplete="new-password" placeholder={creating ? t('integrations:repositories.webhookPlaceholder') : t('integrations:repositories.webhookKeep')} />
        </Form.Item>
        {provider === 'gitea' ? null : (
          <Form.Item
            name="token_scope_attested"
            valuePropName="checked"
            rules={[{
              validator: async (_, value) => {
                if (creating || form.getFieldValue('token')) {
                  if (!value) throw new Error(t('integrations:repositories.confirmProjectToken'))
                }
              },
            }]}
          >
            <Checkbox>
              {t('integrations:repositories.projectTokenNote')}
            </Checkbox>
          </Form.Item>
        )}
        <Form.Item name="tester_enabled" label={<span>{t('integrations:repositories.testerEnabledLabel')}<TermHint title={t('integrations:repositories.testerEnabledLabel')} content={t('integrations:repositories.testerEnabledHint')} /></span>} valuePropName="checked">
          <Switch aria-label={t('integrations:repositories.testerEnabledLabel')} />
        </Form.Item>
        {testerEnabled ? (
          <Form.Item name="verify_command" preserve label={<span>{t('integrations:repositories.verifyLabel')}<TermHint title={t('integrations:repositories.verifyLabel')} content={t('integrations:repositories.verifyHint')} /></span>}>
            <Input className="mono" placeholder={t('integrations:repositories.verifyPlaceholder')} maxLength={512} />
          </Form.Item>
        ) : null}
        <Form.Item
          name="artifact_retention_hours"
          label={t('integrations:repositories.retentionLabel')}
          validateStatus={retentionInputInvalid ? 'error' : undefined}
          help={retentionInputInvalid ? t('integrations:repositories.retentionRange') : undefined}
          rules={[{
            validator: async (_, value) => {
              if (value === null || value === undefined) {
                return
              }
              if (typeof value !== 'number' || !Number.isInteger(value) || value < 24 || value > 2160) {
                throw new Error(t('integrations:repositories.retentionRange'))
              }
            },
          }]}
          extra={<div>
            <div>{t('integrations:repositories.retentionHint')}</div>
            {retentionDaysHint ? <div>{retentionDaysHint}</div> : null}
          </div>}
        >
          <InputNumber
            min={24}
            max={2160}
            precision={0}
            step={24}
            style={{ width: '100%' }}
            placeholder={t('integrations:repositories.retentionPlaceholder')}
            onInput={(raw) => {
              const trimmed = String(raw).trim()
              if (trimmed === '') {
                setRetentionInputInvalid(false)
                return
              }
              const numeric = Number(trimmed)
              setRetentionInputInvalid(!/^\d+$/.test(trimmed) || !Number.isInteger(numeric) || numeric < 24 || numeric > 2160)
            }}
            onChange={() => setRetentionInputInvalid(false)}
          />
        </Form.Item>
        <Form.Item name="git_author_name" label={<span>{t('integrations:repositories.gitAuthorName')}<TermHint title={t('integrations:repositories.gitAuthorHintTitle')} content={t('integrations:repositories.gitAuthorHint')} /></span>} rules={[{ max: 128, message: t('integrations:repositories.gitAuthorNameMax') }]}>
          <Input maxLength={128} disabled={!creating && repository.status === 'enabled'} />
        </Form.Item>
        <Form.Item name="git_author_email" label={t('integrations:repositories.gitAuthorEmail')} rules={[{ max: 254, message: t('integrations:repositories.gitAuthorEmailMax') }]}>
          <Input className="mono" maxLength={254} disabled={!creating && repository.status === 'enabled'} />
        </Form.Item>
        {!creating && repository.status === 'enabled' ? <p className="form-note">{t('integrations:repositories.gitAuthorReadonly')}</p> : null}
      </Form>
    </Modal>
  )
}
