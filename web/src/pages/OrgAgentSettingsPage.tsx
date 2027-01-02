import { useEffect, useState } from 'react'
import { Alert, Button, InputNumber, Space } from 'antd'
import { useTranslation } from 'react-i18next'

import { AdminApiError, adminApi } from '../api/client'
import type {
  ConfigurationCapabilities,
  RunnerEffortOption,
  RunnerProviderOption,
  TenantConfigurationUpdateRequest,
  TenantConfigurationView,
} from '../api/types'
import { AgentIcon } from '../components/AgentIcon'
import { BrainIcon, CapsuleSelect, type CapsuleSelectOption } from '../components/CapsuleSelect'
import { PageHeading } from '../components/PageHeading'
import { ErrorState, LoadingState } from '../components/PageState'
import { agentProviderLabel } from '../content/agent-providers'
import { getLocaleSnapshot, uiText, useAppLocale } from '../i18n'
import { displayRequestError } from '../i18n/requestError'
import { feedback } from '../ui/feedback'
import { durationMinutes, fieldErrorsFrom, minutesToDuration, sameValue } from './tenantConfigForm'

type RoleKey = 'developer' | 'reviewer' | 'tester'
type SelectionSource = 'role' | 'organization' | 'system'

type RunnerFormState = {
  provider: RunnerProviderOption
  effort: RunnerEffortOption
  roleProviders: Record<RoleKey, RunnerProviderOption>
  roleEfforts: Record<RoleKey, RunnerEffortOption>
  taskTimeoutRaw: string
  taskTimeoutMinutes: number | null
  taskTimeoutEdited: boolean
}

const roles: RoleKey[] = ['developer', 'reviewer', 'tester']
const providerValues: Exclude<RunnerProviderOption, ''>[] = ['codex-cli', 'claude-cli', 'pi-cli']
const effortValues: Exclude<RunnerEffortOption, ''>[] = ['low', 'medium', 'high', 'xhigh', 'max']

function toRunnerForm(view: TenantConfigurationView): RunnerFormState {
  const runner = view.config.runner
  const taskTimeoutRaw = runner.task_timeout || ''
  const minutes = durationMinutes(taskTimeoutRaw)
  return {
    provider: runner.provider || '',
    effort: runner.effort || '',
    roleProviders: {
      developer: runner.role_providers?.developer || '',
      reviewer: runner.role_providers?.reviewer || '',
      tester: runner.role_providers?.tester || '',
    },
    roleEfforts: {
      developer: runner.role_efforts?.developer || '',
      reviewer: runner.role_efforts?.reviewer || '',
      tester: runner.role_efforts?.tester || '',
    },
    taskTimeoutRaw,
    taskTimeoutMinutes: minutes > 0 ? minutes : null,
    taskTimeoutEdited: false,
  }
}

function toRunnerPayload(form: RunnerFormState): TenantConfigurationUpdateRequest['config']['runner'] {
  return {
    provider: form.provider,
    effort: form.effort,
    role_providers: {
      developer: form.roleProviders.developer,
      reviewer: form.roleProviders.reviewer,
      tester: form.roleProviders.tester,
    },
    role_efforts: {
      developer: form.roleEfforts.developer,
      reviewer: form.roleEfforts.reviewer,
      tester: form.roleEfforts.tester,
    },
    task_timeout: form.taskTimeoutEdited ? minutesToDuration(form.taskTimeoutMinutes ?? undefined) : form.taskTimeoutRaw,
  }
}

function toUpdateRequest(view: TenantConfigurationView, form: RunnerFormState): TenantConfigurationUpdateRequest {
  return {
    config: {
      codehost: view.config.codehost,
      im: view.config.im,
      runner: toRunnerPayload(form),
    },
    secrets: {},
    expected_revision: view.revision,
  }
}

function resolveSelection(roleValue: string, organizationValue: string): { value: string; source: SelectionSource } {
  if (roleValue) return { value: roleValue, source: 'role' }
  if (organizationValue) return { value: organizationValue, source: 'organization' }
  return { value: '', source: 'system' }
}

export function OrgAgentSettingsPage() {
  const { t } = useTranslation()
  const { locale } = useAppLocale()
  const [view, setView] = useState<TenantConfigurationView>()
  const [form, setForm] = useState<RunnerFormState>()
  const [capabilities, setCapabilities] = useState<ConfigurationCapabilities>()
  const [capabilitiesFailed, setCapabilitiesFailed] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<unknown>()
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let active = true
    adminApi.tenantConfiguration()
      .then((nextView) => {
        if (!active) return
        setView(nextView)
        setForm(toRunnerForm(nextView))
      })
      .catch((reason) => {
        if (active) setError(reason)
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => { active = false }
  }, [])

  useEffect(() => {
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

  const dirty = Boolean(view && form && !sameValue(toRunnerPayload(form), toRunnerPayload(toRunnerForm(view))))

  const reset = () => {
    if (!view) return
    setForm(toRunnerForm(view))
    setFieldErrors({})
  }

  const save = async () => {
    if (!view || !form || !dirty || saving) return
    const issuedLocale = getLocaleSnapshot().locale
    const request = toUpdateRequest(view, form)
    setFieldErrors({})
    setSaving(true)
    try {
      const validation = await adminApi.validateTenantConfiguration(request)
      if (!validation.valid) {
        if (getLocaleSnapshot().locale !== issuedLocale) return
        setFieldErrors(validation.field_errors)
        feedback.message.error(uiText('configuration:agentSettings.save.validationFailed'))
        return
      }
      const updated = await adminApi.updateTenantConfiguration(request)
      setView(updated)
      setForm(toRunnerForm(updated))
      feedback.message.success(uiText('configuration:agentSettings.save.saved'))
    } catch (reason) {
      if (reason instanceof AdminApiError && reason.status === 409) {
        feedback.message.error(uiText('configuration:agentSettings.save.conflict'))
        return
      }
      if (reason instanceof AdminApiError && reason.code === 'validation_failed') {
        if (getLocaleSnapshot().locale === issuedLocale) setFieldErrors(fieldErrorsFrom(reason.details))
        feedback.message.error(uiText('configuration:agentSettings.save.validationFailed'))
        return
      }
      feedback.message.error(displayRequestError(reason, 'configuration:agentSettings.save.failed'))
    } finally {
      setSaving(false)
    }
  }

  if (loading) return <LoadingState />
  if (error) return <ErrorState error={error} />
  if (!view || !form) return <ErrorState error={undefined} fallbackKey="configuration:agentSettings.save.incomplete" />

  const agentOptions: CapsuleSelectOption[] = [
    { value: '', label: t('configuration:agentSettings.options.followSystemDefault') },
    ...providerValues.map((value) => ({
      value,
      label: agentProviderLabel(value),
      icon: <AgentIcon provider={value} />,
      disabled: !(capabilities?.supported_clis?.includes(value) ?? false),
      reason: capabilities?.cli_reasons?.[value],
    })),
  ]
  const effortOptions: CapsuleSelectOption[] = [
    { value: '', label: t('configuration:agentSettings.options.followSystemDefault') },
    ...effortValues.map((value) => ({ value, label: t(`configuration:agentSettings.options.effort.${value}`) })),
  ]
  const reasonText = (reason: string) => t('configuration:agentSettings.options.reason', { reason })

  const setProvider = (value: string) => setForm((current) => current ? { ...current, provider: value as RunnerProviderOption } : current)
  const setEffort = (value: string) => setForm((current) => current ? { ...current, effort: value as RunnerEffortOption } : current)
  const setRoleProvider = (role: RoleKey, value: string) => setForm((current) => current
    ? { ...current, roleProviders: { ...current.roleProviders, [role]: value as RunnerProviderOption } }
    : current)
  const setRoleEffort = (role: RoleKey, value: string) => setForm((current) => current
    ? { ...current, roleEfforts: { ...current.roleEfforts, [role]: value as RunnerEffortOption } }
    : current)

  return (
    <div className="org-agent-settings-page">
      <PageHeading
        eyebrow={t('configuration:agentSettings.title')}
        title={t('configuration:agentSettings.title')}
        action={
          <Space>
            <Button disabled={!dirty || saving} onClick={reset}>
              {t('configuration:agentSettings.actions.discard')}
            </Button>
            <Button type="primary" loading={saving} disabled={!dirty || saving} onClick={() => void save()}>
              {t('configuration:agentSettings.actions.save')}
            </Button>
          </Space>
        }
      />

      {capabilitiesFailed ? (
        <Alert
          className="configuration-alert"
          type="warning"
          showIcon
          message={t('configuration:agentSettings.capabilitiesFailed.title')}
          description={t('configuration:agentSettings.capabilitiesFailed.description')}
        />
      ) : null}
      {Object.keys(fieldErrors).length > 0 ? (
        <Alert
          className="configuration-alert agent-settings-field-errors"
          type="error"
          showIcon
          message={t('configuration:agentSettings.validation.fieldErrorsTitle')}
          description={<ul>{Object.entries(fieldErrors).map(([field, detail]) => <li key={field}><code>{field}</code>{t('common:labelSeparator')}{detail}</li>)}</ul>}
        />
      ) : null}

      <section className="surface-panel agent-settings-card">
        <h2>{t('configuration:agentSettings.cards.defaults')}</h2>
        <div className="agent-default-grid">
          <div className="agent-default-field">
            <span className="agent-default-field__label">{t('configuration:agentSettings.fields.defaultAgent')}</span>
            <CapsuleSelect
              label={t('configuration:agentSettings.fields.defaultAgent')}
              value={form.provider}
              options={agentOptions}
              onChange={setProvider}
              disabled={capabilitiesFailed}
              reasonText={reasonText}
            />
          </div>
          <div className="agent-default-field">
            <span className="agent-default-field__label">{t('configuration:agentSettings.fields.defaultEffort')}</span>
            <CapsuleSelect
              label={t('configuration:agentSettings.fields.defaultEffort')}
              value={form.effort}
              options={effortOptions}
              onChange={setEffort}
              leadingIcon={<BrainIcon />}
            />
          </div>
          <div className="agent-default-field">
            <span className="agent-default-field__label">{t('configuration:agentSettings.fields.taskTimeout')}</span>
            <InputNumber
              aria-label={t('configuration:agentSettings.fields.taskTimeout')}
              min={1}
              max={240}
              precision={0}
              className="mono"
              placeholder={t('configuration:agentSettings.options.followSystemDefault')}
              value={form.taskTimeoutMinutes ?? null}
              onChange={(value) => setForm((current) => current ? {
                ...current,
                taskTimeoutMinutes: typeof value === 'number' && value > 0 ? value : null,
                taskTimeoutEdited: true,
              } : current)}
            />
          </div>
        </div>
      </section>

      <section className="surface-panel agent-settings-card">
        <h2>{t('configuration:agentSettings.cards.roles')}</h2>
        {roles.map((role) => {
          const roleShort = t(`configuration:agentSettings.roles.short.${role}`)
          const providerResolution = resolveSelection(form.roleProviders[role], form.provider)
          const effortResolution = resolveSelection(form.roleEfforts[role], form.effort)
          const providerLabel = providerResolution.value
            ? agentProviderLabel(providerResolution.value)
            : t('configuration:agentSettings.options.followSystemDefault')
          const effortLabel = effortResolution.value
            ? t(`configuration:agentSettings.options.effort.${effortResolution.value}`)
            : t('configuration:agentSettings.options.followSystemDefault')
          const unsupported = Boolean(
            capabilities
            && providerResolution.value
            && !capabilities.supported_clis?.includes(providerResolution.value),
          )
          return (
            <div className="agent-role-row" data-role={role} key={role}>
              <div className="agent-role-info">
                <strong>{t(`configuration:agentSettings.roles.${role}`)}</strong>
              </div>
              <div className="agent-role-controls">
                <CapsuleSelect
                  label={t('configuration:agentSettings.controls.roleAgent', { role: roleShort })}
                  value={form.roleProviders[role]}
                  options={agentOptions}
                  onChange={(value) => setRoleProvider(role, value)}
                  disabled={capabilitiesFailed}
                  reasonText={reasonText}
                />
                <CapsuleSelect
                  label={t('configuration:agentSettings.controls.roleEffort', { role: roleShort })}
                  value={form.roleEfforts[role]}
                  options={effortOptions}
                  onChange={(value) => setRoleEffort(role, value)}
                  leadingIcon={<BrainIcon />}
                />
              </div>
              <div className="agent-role-effective">
                <span className="agent-role-effective__label">{t('configuration:agentSettings.effective.title')}</span>
                <div className="agent-role-effective__line">
                  <span className="agent-role-effective__value">
                    {providerResolution.value ? <AgentIcon provider={providerResolution.value} /> : null}
                    {providerLabel}
                  </span>
                  <span className="agent-role-effective__source">
                    {t(`configuration:agentSettings.effective.sources.${providerResolution.source}`)}
                  </span>
                </div>
                <div className="agent-role-effective__line">
                  <span className="agent-role-effective__value">{effortLabel}</span>
                  <span className="agent-role-effective__source">
                    {t(`configuration:agentSettings.effective.sources.${effortResolution.source}`)}
                  </span>
                </div>
                {unsupported ? (
                  <span role="alert" className="agent-role-effective__warning">
                    {t('configuration:agentSettings.effective.unsupported', { tool: agentProviderLabel(providerResolution.value) })}
                  </span>
                ) : null}
              </div>
            </div>
          )
        })}
      </section>
    </div>
  )
}
