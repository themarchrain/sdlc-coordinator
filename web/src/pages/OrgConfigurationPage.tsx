import { useEffect, useState } from 'react'
import type { FormInstance } from 'antd'
import {
  Alert,
  Button,
  Checkbox,
  Divider,
  Form,
  Input,
  InputNumber,
  Select,
  Steps,
  Switch,
  Tag,
} from 'antd'

import { CheckCircleOutlined, PlusOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

import { AdminApiError, adminApi } from '../api/client'
import type {
  ConfigurationCapabilities,
  ConfigurationValidationResult,
  Person,
  TenantConfigurationUpdateRequest,
  TenantConfigurationView,
} from '../api/types'
import { AgentIcon } from '../components/AgentIcon'
import { agentProviderLabel } from '../content/agent-providers'
import { ErrorState, LoadingState } from '../components/PageState'
import { PageHeading } from '../components/PageHeading'
import { TermHint } from '../components/TermHint'
import { getLocaleSnapshot, uiText, useAppLocale } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import {
  buildRuntimePeopleFields,
  loadAllPeople,
  personCodeHostIdentity,
  personLabel,
  resolveTenantConfigurationPeople,
  type ConfigurationPeopleSelection,
} from './configurationPeople'
import { feedback } from '../ui/feedback'

type OrgConfigSecrets = NonNullable<TenantConfigurationUpdateRequest['secrets']>
type OrgConfigFormValues = TenantConfigurationUpdateRequest['config'] & {
  // 表单内超时以分钟编辑，提交前换算回时长字符串（空=跟随系统默认）。
  runner?: TenantConfigurationUpdateRequest['config']['runner'] & { task_timeout_minutes?: number }
  people: ConfigurationPeopleSelection
  secrets: OrgConfigSecrets
}

const stepTitles = ['codehost', 'notification', 'summary'] as const
const effortLevels = ['low', 'medium', 'high', 'xhigh', 'max']
const roleEffortFields = [
  { role: 'developer', labelKey: 'developerEffort' },
  { role: 'reviewer', labelKey: 'reviewerEffort' },
  { role: 'tester', labelKey: 'testerEffort' },
] as const

// OrgConfigurationPage 是组织管理员的组织段配置向导：代码仓库默认值、
// 接续开发白名单、IM 通知与固定提醒人。保存即热生效，无需重启。
export function OrgConfigurationPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [form] = Form.useForm<OrgConfigFormValues>()
  const [view, setView] = useState<TenantConfigurationView>()
  const [people, setPeople] = useState<Person[]>([])
  const [capabilities, setCapabilities] = useState<ConfigurationCapabilities>()
  const [capabilitiesFailed, setCapabilitiesFailed] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [step, setStep] = useState(0)
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    Promise.all([adminApi.tenantConfiguration(), loadAllPeople()])
      .then(([nextView, allPeople]) => {
        setView(nextView)
        setPeople(allPeople)
        form.setFieldsValue(toFormValues(nextView, allPeople))
      })
      .catch(setError)
      .finally(() => setLoading(false))
  }, [form])

  useEffect(() => {
    // 执行 CLI 的可选集合从系统能力派生；读取失败 fail closed（全部禁用），
    // 绝不回退成全部可选。
    let active = true
    setCapabilities((prev) => prev ? { ...prev, cli_reasons: {} } : prev)
    setCapabilitiesFailed(false)
    adminApi.configurationCapabilities()
      .then((next) => { if (active) setCapabilities(next) })
      .catch(() => { if (active) setCapabilitiesFailed(true) })
    return () => { active = false }
  }, [locale])

  useEffect(() => {
    setFieldErrors({})
  }, [locale])

  const stepItems = stepTitles.map((key) => ({ title: t(`configuration:org.steps.${key}`) }))

  const save = async () => {
    if (!view) return
    const issuedLocale = getLocaleSnapshot().locale
    setFieldErrors({})
    try {
      const values = await form.validateFields()
      const secrets = values.secrets || {}
      const clearWithNewValue =
        (secrets.clear_telegram_bot_token && secrets.telegram_bot_token) ||
        (secrets.clear_feishu_secret && secrets.feishu_secret)
      if (clearWithNewValue) {
        feedback.message.error(uiText('configuration:org.save.clearConflict'))
        return
      }
      // 表单与加载视图等价时直接跳过：不校验、不写入、不递增 revision，
      // 也避免成功提示掩盖一次无实际效果的操作。此处早于 setSaving，
      // 因此按钮不会闪现加载态。
      if (!hasConfigurationChanges(values, view, people)) {
        feedback.message.info(uiText('configuration:org.save.unchanged'))
        return
      }
      setSaving(true)
      const request = toUpdateRequest(values, people, view, view?.revision ?? 0)
      const validation: ConfigurationValidationResult = await adminApi.validateTenantConfiguration(request)
      if (!validation.valid) {
        if (getLocaleSnapshot().locale !== issuedLocale) return
        setFieldErrors(validation.field_errors)
        feedback.message.error(uiText('configuration:org.save.validationFailed'))
        return
      }
      const updated = await adminApi.updateTenantConfiguration(request)
      setView(updated)
      // 密钥子树整体重置：已勾选的「明确清除」与残留输入若不重置，会在
      // 下一次保存被深合并保留，导致新密钥被 clear 优先级静默吞掉。
      form.resetFields([['secrets']])
      form.setFieldsValue(toFormValues(updated, people))
      feedback.message.success(uiText('configuration:org.save.saved'))
    } catch (reason) {
      if (reason instanceof AdminApiError && reason.code === 'validation_failed') {
        if (getLocaleSnapshot().locale === issuedLocale) {
          setFieldErrors(fieldErrorsFrom(reason.details))
        }
        feedback.message.error(uiText('configuration:org.save.validationFailed'))
        return
      }
      feedback.message.error(displayRequestError(reason, 'configuration:org.save.failed'))
    } finally {
      setSaving(false)
    }
  }

  if (loading) return <LoadingState />
  if (error) return <ErrorState error={error} />
  if (!view) return <ErrorState error={undefined} fallbackKey="configuration:org.save.incomplete" />

  return <div className="org-configuration-page">
    <PageHeading
      eyebrow={t('configuration:org.eyebrow')}
      title={t('configuration:org.title')}
      action={<Button onClick={() => navigate('/org')}>{t('configuration:org.back')}</Button>}
    />

    <section className="surface-panel configuration-shell">
      <div className="configuration-workbench">
        <Steps current={step} items={stepItems} size="small" responsive={false} labelPlacement="vertical" />
        <Divider />
        <Form form={form} layout="vertical" requiredMark="optional" className="configuration-form">
          <div hidden={step !== 0}><CodeHostStep people={people} capabilities={capabilities} capabilitiesFailed={capabilitiesFailed} onManagePeople={() => navigate('/people', { state: { returnTo: '/org/settings' } })} /></div>
          <div hidden={step !== 1}><NotificationStep secrets={view.secrets} people={people} /></div>
          <div hidden={step !== 2}><SummaryStep form={form} fieldErrors={fieldErrors} /></div>
        </Form>
        <div className="configuration-actions">
          <Button disabled={step === 0 || saving} onClick={() => setStep((current) => current - 1)}>{t('configuration:org.actions.previous')}</Button>
          {step < stepItems.length - 1
            ? <Button type="primary" onClick={() => setStep((current) => current + 1)}>{t('configuration:org.actions.next')}</Button>
            : <Button type="primary" icon={<CheckCircleOutlined />} loading={saving} onClick={save}>{t('configuration:org.actions.save')}</Button>}
        </div>
      </div>
    </section>
  </div>
}

function CodeHostStep({ people, capabilities, capabilitiesFailed, onManagePeople }: { people: Person[]; capabilities?: ConfigurationCapabilities; capabilitiesFailed: boolean; onManagePeople: () => void }) {
  const { t } = useTranslation()
  const provider = Form.useWatch(['codehost', 'provider']) || 'gitlab'
  const baseURL = Form.useWatch(['codehost', 'base_url']) || ''

  const selectedRework: string[] = Form.useWatch(['people', 'rework_person_ids']) || []
  const codeHostOptions = people.filter((person) => {
    const identity = personCodeHostIdentity(person, provider, baseURL)
    return identity && Number.isInteger(Number(identity.external_user_id)) && Number(identity.external_user_id) > 0 && (person.enabled || selectedRework.includes(person.person_id))
  }).map((person) => ({ value: person.person_id, label: personLabel(person, provider, baseURL), disabled: !person.enabled }))
  return <div>
    <div className="configuration-form-grid">
      <Form.Item name={['codehost', 'provider']} label={t('configuration:org.codehost.provider')} rules={[{ required: true }]}><Select aria-label={t('configuration:org.codehost.provider')} options={[{ value: 'gitlab', label: 'GitLab' }, { value: 'gitea', label: 'Gitea' }, { value: 'github', label: 'GitHub' }]} /></Form.Item>
      <Form.Item name={['codehost', 'base_url']} label={<span>{t('configuration:org.codehost.baseUrl')}<TermHint title={t('configuration:org.codehost.baseUrlHintTitle')} content={t('configuration:org.codehost.baseUrlHint')} /></span>} rules={[{ required: true }, { validator: validateHTTPURL }]}><Input placeholder="https://gitlab.example.com" /></Form.Item>
      <Form.Item name={['codehost', 'auto_merge_enabled']} label={<span>{t('configuration:org.codehost.autoMerge')}<TermHint title={t('configuration:org.codehost.autoMergeHintTitle')} content={t('configuration:org.codehost.autoMergeHint')} /></span>} valuePropName="checked">
        <Switch aria-label={t('configuration:org.codehost.autoMerge')} checkedChildren={t('configuration:org.notification.enabled')} unCheckedChildren={t('configuration:org.notification.disabled')} />
      </Form.Item>
      {capabilitiesFailed ? <Alert className="configuration-alert" type="warning" showIcon message={t('configuration:org.codehost.capabilitiesFailedTitle')} description={t('configuration:org.codehost.capabilitiesFailedDescription')} /> : null}
      <Form.Item name={['runner', 'provider']} label={t('configuration:org.codehost.runner')}>
        <Select
          aria-label={t('configuration:org.codehost.runner')}
          disabled={capabilitiesFailed}
          options={[{ value: '', label: t('configuration:org.codehost.followDefault') }, ...['codex-cli', 'claude-cli', 'pi-cli'].map((value) => {
            const reason = capabilities?.cli_reasons?.[value]
            const supported = capabilities?.supported_clis?.includes(value) ?? false
            return {
              value,
              disabled: !supported,
              label: <span className="agent-provider-label"><AgentIcon provider={value} />{agentProviderLabel(value)}{reason ? <span className="cli-option-reason">{t('configuration:org.codehost.reason', { reason })}</span> : null}</span>,
            }
          })]}
        />
      </Form.Item>
      <Form.Item name={['runner', 'effort']} label={<span>{t('configuration:org.codehost.effort')}<TermHint title={t('configuration:org.codehost.effortHintTitle')} content={t('configuration:org.codehost.effortHint')} /></span>}>
        <Select aria-label={t('configuration:org.codehost.effort')} allowClear options={effortLevels.map((value) => ({ value, label: value }))} />
      </Form.Item>
      {roleEffortFields.map(({ role, labelKey }) => {
        const label = t(`configuration:org.codehost.${labelKey}`)
        return (
          <Form.Item key={role} name={['runner', 'role_efforts', role]} getValueProps={(value) => ({ value: value || undefined })} label={<span>{label}<TermHint title={label} content={t(`configuration:org.codehost.${role}EffortHint`)} /></span>}>
            <Select aria-label={label} allowClear placeholder={t('configuration:org.codehost.roleEffortPlaceholder')} options={effortLevels.map((value) => ({ value, label: value }))} />
          </Form.Item>
        )
      })}
      <Form.Item name={['runner', 'task_timeout_minutes']} label={t('configuration:org.codehost.timeout')} extra={t('configuration:org.codehost.timeoutExtra')}>
        <InputNumber aria-label={t('configuration:org.codehost.timeout')} min={1} max={240} precision={0} className="mono" placeholder={t('configuration:org.codehost.followDefault')} />
      </Form.Item>
      <Form.Item name={['people', 'rework_person_ids']} label={<span>{t('configuration:org.codehost.rework')}<TermHint title={t('configuration:org.codehost.reworkHintTitle')} content={t('configuration:org.codehost.reworkHint')} /></span>}><Select mode="multiple" options={codeHostOptions} placeholder={t('configuration:org.codehost.selectPeople')} /></Form.Item>
    </div>
    <div className="configuration-inline-title configuration-inline-title--end"><Button icon={<PlusOutlined />} onClick={onManagePeople}>{t('configuration:org.codehost.managePeople')}</Button></div>
    <LegacyIDValues />
  </div>
}

function NotificationStep({ secrets, people }: { secrets: TenantConfigurationView['secrets']; people: Person[] }) {
  const { t } = useTranslation()
  const selected: string[] = Form.useWatch(['people', 'reviewer_person_ids']) || []
  const options = people.filter((person) => person.enabled || selected.includes(person.person_id)).map((person) => ({ value: person.person_id, label: personLabel(person), disabled: !person.enabled }))
  const provider = Form.useWatch(['im', 'provider']) || ''
  return <div className="configuration-form-grid">
    <Form.Item name={['im', 'provider']} label={t('configuration:org.notification.provider')}>
      <Select aria-label={t('configuration:org.notification.provider')} allowClear options={[{ value: 'telegram', label: 'Telegram' }, { value: 'feishu', label: t('configuration:org.notification.feishu') }]} placeholder={t('configuration:org.notification.providerPlaceholder')} />
    </Form.Item>
    {provider === 'telegram' ? <>
      <SecretField name="telegram_bot_token" clearName="clear_telegram_bot_token" label={t('configuration:org.notification.telegramToken')} configured={secrets.telegram_bot_token_configured} />
      <Form.Item name={['im', 'telegram', 'default_chat_id']} label={t('configuration:org.notification.telegramChat')} extra={t('configuration:org.notification.telegramChatExtra')}><Input className="mono" placeholder="-100123456789" /></Form.Item>
      <Form.Item name={['im', 'telegram', 'api_base']} label={t('configuration:org.notification.telegramApi')} extra={t('configuration:org.notification.telegramApiExtra')}><Input className="mono" placeholder="https://api.telegram.org" /></Form.Item>
    </> : null}
    {provider === 'feishu' ? <>
      <Form.Item name={['im', 'feishu', 'webhook_url']} label={t('configuration:org.notification.feishuWebhook')} rules={[{ validator: validateHTTPURL }]}><Input className="mono" placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/..." /></Form.Item>
      <SecretField name="feishu_secret" clearName="clear_feishu_secret" label={t('configuration:org.notification.feishuSecret')} configured={secrets.feishu_secret_configured} optional />
    </> : null}
    <Form.Item name={['people', 'reviewer_person_ids']} label={t('configuration:org.notification.reviewers')} extra={t('configuration:org.notification.reviewersExtra')}><Select mode="multiple" options={options} placeholder={t('configuration:org.notification.reviewersPlaceholder')} /></Form.Item>
    <LegacyReviewerValues />
  </div>
}

function LegacyIDValues() {
  const { t } = useTranslation()
  return <Form.List name={['people', 'legacy_rework_user_ids']}>{(fields, { remove }) => fields.length ? <div className="configuration-legacy-values"><span>{t('configuration:org.codehost.legacyRework')}</span>{fields.map((field, index) => <Form.Item noStyle shouldUpdate key={field.key}>{({ getFieldValue }) => { const value = getFieldValue(['people', 'legacy_rework_user_ids', index]); return <Tag closable aria-label={t('configuration:org.codehost.removeLegacyRework', { value })} onClose={() => remove(field.name)}>{value}</Tag> }}</Form.Item>)}</div> : null}</Form.List>
}

function LegacyReviewerValues() {
  const { t } = useTranslation()
  return <Form.List name={['people', 'legacy_reviewer_mentions']}>{(fields, { remove }) => fields.length ? <div className="configuration-legacy-values"><span>{t('configuration:org.notification.legacyReviewers')}</span>{fields.map((field, index) => <Form.Item noStyle shouldUpdate key={field.key}>{({ getFieldValue }) => { const value = getFieldValue(['people', 'legacy_reviewer_mentions', index]); return <Tag closable aria-label={t('configuration:org.notification.removeLegacyReviewer', { value })} onClose={() => remove(field.name)}>{value}</Tag> }}</Form.Item>)}</div> : null}</Form.List>
}

function SummaryStep({ form, fieldErrors }: { form: FormInstance<OrgConfigFormValues>; fieldErrors: Record<string, string> }) {
  const { t } = useTranslation()
  const values = Form.useWatch([], form) as OrgConfigFormValues | undefined
  return <div className="configuration-summary">
    <h2>{t('configuration:org.summary.title')}</h2>
    <p>{t('configuration:org.summary.description')}</p>
    <div className="configuration-summary-grid">
      <div><span>{t('configuration:org.summary.codehost')}</span><strong>{values?.codehost?.base_url || t('configuration:org.summary.notFilled')}</strong></div>
      <div><span>{t('configuration:org.summary.notification')}</span><strong>{imProviderLabel(values?.im?.provider)}</strong></div>
      <div><span>{t('configuration:org.summary.runner')}</span><strong><span className="agent-provider-label"><AgentIcon provider={values?.runner?.provider} />{agentProviderLabel(values?.runner?.provider) || t('configuration:org.summary.followDefault')}</span></strong></div>
      <div><span>{t('configuration:org.summary.effort')}</span><strong>{values?.runner?.effort || t('configuration:org.summary.followDefault')}</strong></div>
      {roleEffortFields.map(({ role, labelKey }) => (
        <div key={role}><span>{t(`configuration:org.summary.${labelKey}`)}</span><strong>{values?.runner?.role_efforts?.[role] || t('configuration:org.summary.followOrgDefaultWithFallback')}</strong></div>
      ))}
      <div><span>{t('configuration:org.summary.timeout')}</span><strong>{values?.runner?.task_timeout_minutes ? t('configuration:org.summary.minutes', { minutes: values.runner.task_timeout_minutes }) : t('configuration:org.summary.followDefault')}</strong></div>
    </div>
    {Object.keys(fieldErrors).length > 0 ? <Alert type="error" showIcon message={t('configuration:org.summary.fieldErrorsTitle')} description={<ul>{Object.entries(fieldErrors).map(([field, detail]) => <li key={field}><code>{field}</code>{t('common:labelSeparator')}{detail}</li>)}</ul>} /> : null}
  </div>
}

type SecretFieldName = string | (string | number)[]
function SecretField({ name, clearName, label, configured, optional = false }: { name: SecretFieldName; clearName: SecretFieldName; label: string; configured: boolean; optional?: boolean }) {
  const { t } = useTranslation()
  return <div className="configuration-secret-field">
    <div className="configuration-secret-label"><span>{label}{optional ? t('configuration:secret.optional') : ''}</span>{configured ? <Tag color="success">{t('configuration:secret.configured')}</Tag> : <Tag>{t('configuration:secret.missing')}</Tag>}</div>
    <Form.Item name={typeof name === 'string' ? ['secrets', name] : name}><Input.Password autoComplete="new-password" placeholder={configured ? t('configuration:secret.keepPlaceholder') : t('configuration:secret.enterPlaceholder')} /></Form.Item>
    <Form.Item name={typeof clearName === 'string' ? ['secrets', clearName] : clearName} valuePropName="checked"><Checkbox>{t('configuration:secret.clear')}</Checkbox></Form.Item>
  </div>
}

function toFormValues(view: TenantConfigurationView, people: Person[]): OrgConfigFormValues {
  const roleEfforts = view.config.runner.role_efforts
  return {
    codehost: { ...view.config.codehost, rework_allowed_user_ids: view.config.codehost.rework_allowed_user_ids || [] },
    im: { ...view.config.im, reviewer_mentions: view.config.im.reviewer_mentions || [] },
    runner: {
      provider: view.config.runner.provider || '',
      effort: view.config.runner.effort || '',
      role_efforts: {
        developer: roleEfforts?.developer || '',
        reviewer: roleEfforts?.reviewer || '',
        tester: roleEfforts?.tester || '',
      },
      task_timeout: view.config.runner.task_timeout || '',
      task_timeout_minutes: durationMinutes(view.config.runner.task_timeout),
    },
    people: resolveTenantConfigurationPeople(view, people),
    secrets: {},
  }
}

function toUpdateRequest(values: OrgConfigFormValues, people: Person[], view: TenantConfigurationView | undefined, expectedRevision: number): TenantConfigurationUpdateRequest {
  const resolved = buildRuntimePeopleFields(values.people, people, values.codehost.provider, values.codehost.base_url)
  return {
    config: {
      codehost: {
        ...values.codehost,
        rework_allowed_user_ids: resolved.rework_allowed_user_ids,
      },
      im: {
        ...values.im,
        // mention_map 没有页面表单项（仅 API 可写），表单取值不含它：
        // 保存载荷必须回填加载值，否则整行替换语义会把 @提及映射清空。
        telegram: { ...values.im.telegram, mention_map: view?.config.im.telegram.mention_map ?? {} },
        feishu: { ...values.im.feishu, mention_map: view?.config.im.feishu.mention_map ?? {} },
        reviewer_mentions: resolved.reviewer_mentions,
      },
      runner: {
        provider: values.runner?.provider ?? '',
        effort: values.runner?.effort ?? '',
        role_efforts: {
          developer: values.runner?.role_efforts?.developer ?? '',
          reviewer: values.runner?.role_efforts?.reviewer ?? '',
          tester: values.runner?.role_efforts?.tester ?? '',
        },
        task_timeout: minutesToDuration(values.runner?.task_timeout_minutes),
      },
    },
    secrets: values.secrets || {},
    expected_revision: expectedRevision,
  }
}

// hasConfigurationChanges 用与 save 完全相同的规范化路径比较表单与加载视图：
// toFormValues + toUpdateRequest 负责超时换算、mention_map 回填、空数组归一与
// 人员 ID 解析，因此编辑后改回原值也会被判为未变更。密钥只在输入非空值，
// 或对已配置密钥勾选「明确清除」时才算改动。
function hasConfigurationChanges(values: OrgConfigFormValues, view: TenantConfigurationView, people: Person[]): boolean {
  const loaded = toUpdateRequest(toFormValues(view, people), people, view, view.revision)
  const incoming = toUpdateRequest(values, people, view, view.revision)
  return !sameValue(incoming.config, loaded.config) || hasSecretChanges(values.secrets, view.secrets)
}

function hasSecretChanges(secrets: OrgConfigSecrets | undefined, status: TenantConfigurationView['secrets']): boolean {
  if (!secrets) return false
  if ((secrets.telegram_bot_token || '').trim() !== '') return true
  if ((secrets.feishu_secret || '').trim() !== '') return true
  return Boolean(secrets.clear_telegram_bot_token && status.telegram_bot_token_configured)
    || Boolean(secrets.clear_feishu_secret && status.feishu_secret_configured)
}

// sameValue 做结构比较并忽略对象键顺序；缺失键与 undefined 等价。
function sameValue(left: unknown, right: unknown): boolean {
  if (left === right) return true
  if (Array.isArray(left) || Array.isArray(right)) {
    if (!Array.isArray(left) || !Array.isArray(right) || left.length !== right.length) return false
    return left.every((item, index) => sameValue(item, right[index]))
  }
  if (left && right && typeof left === 'object' && typeof right === 'object') {
    const leftRecord = left as Record<string, unknown>
    const rightRecord = right as Record<string, unknown>
    const keys = new Set([...Object.keys(leftRecord), ...Object.keys(rightRecord)])
    return [...keys].every((key) => sameValue(leftRecord[key], rightRecord[key]))
  }
  return false
}

// durationMinutes 把时长字符串换算为分钟；空值或非常规形态回 0（表单空态）。
function durationMinutes(raw: string): number {
  const match = /^(\d+(?:\.\d+)?)(ms|s|m|h)$/.exec((raw || '').trim())
  if (!match) return 0
  const amount = Number(match[1])
  switch (match[2]) {
    case 'ms': return Math.max(0, Math.round(amount / 60000))
    case 's': return Math.max(0, Math.round(amount / 60))
    case 'h': return Math.round(amount * 60)
    default: return Math.round(amount)
  }
}

// minutesToDuration 把分钟换算回时长字符串；空/非正数返回空串（跟随系统默认）。
function minutesToDuration(minutes?: number): string {
  const value = Number(minutes)
  return Number.isFinite(value) && value > 0 ? `${Math.round(value)}m` : ''
}

function imProviderLabel(provider?: string) {
  if (!provider) return uiText('configuration:org.notification.notConfigured')
  return ({ telegram: 'Telegram', feishu: uiText('configuration:org.notification.feishu') } as Record<string, string>)[provider] ?? provider
}

function fieldErrorsFrom(details: unknown): Record<string, string> {
  if (!details || typeof details !== 'object') return {}
  const result: Record<string, string> = {}
  for (const [field, detail] of Object.entries(details as Record<string, unknown>)) {
    result[field] = String(detail)
  }
  return result
}

function validateHTTPURL(_: unknown, value?: string) {
  if (!value) return Promise.resolve()
  try {
    const parsed = new URL(value)
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? Promise.resolve()
      : Promise.reject(new Error(uiText('configuration:validation.httpOnly')))
  } catch {
    return Promise.reject(new Error(uiText('configuration:validation.httpFull')))
  }
}
