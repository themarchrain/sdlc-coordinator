import { useEffect, useState } from 'react'
import { Alert, Button, Input, Space } from 'antd'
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
import { fieldErrorsFrom, minutesToDuration, sameValue } from './tenantConfigForm'

type RoleKey = 'developer' | 'reviewer' | 'tester'
type SelectionSource = 'role' | 'organization' | 'system'
type TimeoutFieldState = {
  raw: string
  input: string
  edited: boolean
}

type RunnerFormState = {
  provider: RunnerProviderOption
  effort: RunnerEffortOption
  roleProviders: Record<RoleKey, RunnerProviderOption>
  roleEfforts: Record<RoleKey, RunnerEffortOption>
  taskTimeout: TimeoutFieldState
  roleTaskTimeouts: Record<RoleKey, TimeoutFieldState>
}

const roles: RoleKey[] = ['developer', 'reviewer', 'tester']
const providerValues: Exclude<RunnerProviderOption, ''>[] = ['codex-cli', 'claude-cli', 'pi-cli']
const effortValues: Exclude<RunnerEffortOption, ''>[] = ['low', 'medium', 'high', 'xhigh', 'max']

function timeoutMinutes(raw: string): number {
  const value = raw.trim()
  if (!value) return 0
  let total = 0
  let consumed = ''
  for (const match of value.matchAll(/(\d+(?:\.\d+)?)(ms|s|m|h)/g)) {
    consumed += match[0]
    const amount = Number(match[1])
    switch (match[2]) {
      case 'ms': total += amount / 60000; break
      case 's': total += amount / 60; break
      case 'h': total += amount * 60; break
      default: total += amount
    }
  }
  return consumed === value ? Math.round(total) : 0
}

function toTimeoutField(raw = ''): TimeoutFieldState {
  const minutes = timeoutMinutes(raw)
  return { raw, input: minutes > 0 ? String(minutes) : '', edited: false }
}

function isTimeoutInputValid(input: string): boolean {
  const trimmed = input.trim()
  if (!trimmed) return true
  if (!/^\d+$/.test(trimmed)) return false
  const value = Number(trimmed)
  return Number.isInteger(value) && value >= 1 && value <= 240
}

function timeoutPayloadValue(field: TimeoutFieldState): string {
  if (!field.edited) return field.raw
  const trimmed = field.input.trim()
  if (!trimmed) return ''
  if (!isTimeoutInputValid(trimmed)) return field.input
  return minutesToDuration(Number(trimmed))
}

function toRunnerForm(view: TenantConfigurationView): RunnerFormState {
  const runner = view.config.runner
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
    taskTimeout: toTimeoutField(runner.task_timeout || ''),
    roleTaskTimeouts: {
      developer: toTimeoutField(runner.role_task_timeouts?.developer || ''),
      reviewer: toTimeoutField(runner.role_task_timeouts?.reviewer || ''),
      tester: toTimeoutField(runner.role_task_timeouts?.tester || ''),
    },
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
    role_task_timeouts: {
      developer: timeoutPayloadValue(form.roleTaskTimeouts.developer),
      reviewer: timeoutPayloadValue(form.roleTaskTimeouts.reviewer),
      tester: timeoutPayloadValue(form.roleTaskTimeouts.tester),
    },
    task_timeout: timeoutPayloadValue(form.taskTimeout),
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

function resolveTimeoutSelection(roleField: TimeoutFieldState, defaultField: TimeoutFieldState, systemLabel: string): { value: string; source: SelectionSource } {
  const roleText = roleField.edited ? roleField.input.trim() : roleField.raw.trim()
  if (roleText) {
    const minutes = roleField.edited
      ? (isTimeoutInputValid(roleText) ? Number(roleText) : 0)
      : timeoutMinutes(roleText)
    if (minutes > 0) return { value: `${minutes}m`, source: 'role' }
    if (roleField.edited) return { value: roleText, source: 'role' }
  }
  const defaultText = defaultField.edited ? defaultField.input.trim() : defaultField.raw.trim()
  if (defaultText) {
    const minutes = defaultField.edited
      ? (isTimeoutInputValid(defaultText) ? Number(defaultText) : 0)
      : timeoutMinutes(defaultText)
    if (minutes > 0) return { value: `${minutes}m`, source: 'organization' }
    if (defaultField.edited) return { value: defaultText, source: 'organization' }
  }
  return { value: systemLabel, source: 'system' }
}

function TimeoutInput({ ariaLabel, placeholder, unit, errorText, value, invalid, onChange }: {
  ariaLabel: string
  placeholder: string
  unit: string
  errorText: string
  value: string
  invalid: boolean
  onChange: (value: string) => void
}) {
  return (
    <div className={`agent-timeout-field${invalid ? ' agent-timeout-field--invalid' : ''}`}>
      <div className="agent-timeout-input">
        <Input
          aria-label={ariaLabel}
          aria-invalid={invalid || undefined}
          inputMode="numeric"
          placeholder={placeholder}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
        <span className="agent-timeout-input__unit">{unit}</span>
      </div>
      {invalid ? <span className="agent-timeout-field__error">{errorText}</span> : null}
    </div>
  )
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
  const hasTimeoutErrors = Boolean(form && (
    !isTimeoutInputValid(form.taskTimeout.input)
    || !isTimeoutInputValid(form.roleTaskTimeouts.developer.input)
    || !isTimeoutInputValid(form.roleTaskTimeouts.reviewer.input)
    || !isTimeoutInputValid(form.roleTaskTimeouts.tester.input)
  ))

  const reset = () => {
    if (!view) return
    setForm(toRunnerForm(view))
    setFieldErrors({})
  }

  const save = async () => {
    if (!view || !form || !dirty || saving || hasTimeoutErrors) return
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

  const defaultShort = t('configuration:agentSettings.options.defaultShort')
  const agentOptions: CapsuleSelectOption[] = [
    { value: '', label: t('configuration:agentSettings.options.followSystemDefault'), triggerLabel: defaultShort },
    ...providerValues.map((value) => ({
      value,
      label: agentProviderLabel(value),
      icon: <AgentIcon provider={value} />,
      disabled: !(capabilities?.supported_clis?.includes(value) ?? false),
      reason: capabilities?.cli_reasons?.[value],
    })),
  ]
  const effortOptions: CapsuleSelectOption[] = [
    { value: '', label: t('configuration:agentSettings.options.followSystemDefault'), triggerLabel: defaultShort },
    ...effortValues.map((value) => ({ value, label: t(`configuration:agentSettings.options.effort.${value}`) })),
  ]
  const reasonText = (reason: string) => t('configuration:agentSettings.options.reason', { reason })
  const sourceLabel = (source: SelectionSource) => t(`configuration:agentSettings.effective.sources.${source}`)
  const chipClass = (source: SelectionSource) => `agent-effective-chip${source === 'role' ? ' agent-effective-chip--override' : ''}`
  const timeoutPlaceholder = defaultShort
  const timeoutUnit = t('configuration:agentSettings.fields.timeoutUnit')
  const timeoutError = t('configuration:agentSettings.validation.timeoutRange')

  const setProvider = (value: string) => setForm((current) => current ? { ...current, provider: value as RunnerProviderOption } : current)
  const setEffort = (value: string) => setForm((current) => current ? { ...current, effort: value as RunnerEffortOption } : current)
  const setRoleProvider = (role: RoleKey, value: string) => setForm((current) => current
    ? { ...current, roleProviders: { ...current.roleProviders, [role]: value as RunnerProviderOption } }
    : current)
  const setRoleEffort = (role: RoleKey, value: string) => setForm((current) => current
    ? { ...current, roleEfforts: { ...current.roleEfforts, [role]: value as RunnerEffortOption } }
    : current)
  const setTaskTimeout = (value: string) => setForm((current) => current
    ? { ...current, taskTimeout: { ...current.taskTimeout, input: value, edited: true } }
    : current)
  const setRoleTaskTimeout = (role: RoleKey, value: string) => setForm((current) => current
    ? { ...current, roleTaskTimeouts: { ...current.roleTaskTimeouts, [role]: { ...current.roleTaskTimeouts[role], input: value, edited: true } } }
    : current)

  return (
    <div className="org-agent-settings-page">
      <PageHeading
        eyebrow={t('configuration:org.eyebrow')}
        title={t('configuration:agentSettings.title')}
        action={
          <Space>
            <Button disabled={!dirty || saving} onClick={reset}>
              {t('configuration:agentSettings.actions.discard')}
            </Button>
            <Button type="primary" loading={saving} disabled={!dirty || saving || hasTimeoutErrors} onClick={() => void save()}>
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
          <div className="agent-default-field agent-default-field--agent">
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
          <div className="agent-default-field agent-default-field--effort">
            <span className="agent-default-field__label">{t('configuration:agentSettings.fields.defaultEffort')}</span>
            <CapsuleSelect
              label={t('configuration:agentSettings.fields.defaultEffort')}
              value={form.effort}
              options={effortOptions}
              onChange={setEffort}
              leadingIcon={<BrainIcon />}
            />
          </div>
          <div className="agent-default-field agent-default-field--timeout">
            <span className="agent-default-field__label">{t('configuration:agentSettings.fields.taskTimeout')}</span>
            <TimeoutInput
              ariaLabel={t('configuration:agentSettings.fields.taskTimeoutAria')}
              placeholder={timeoutPlaceholder}
              unit={timeoutUnit}
              errorText={timeoutError}
              value={form.taskTimeout.input}
              invalid={!isTimeoutInputValid(form.taskTimeout.input)}
              onChange={setTaskTimeout}
            />
          </div>
        </div>
      </section>

      <section className="surface-panel agent-settings-card">
        <div className="agent-settings-card__header">
          <h2>{t('configuration:agentSettings.cards.roles')}</h2>
          <span className="agent-settings-legend">
            <span><i className="agent-settings-legend__dot agent-settings-legend__dot--override" aria-hidden="true" />{t('configuration:agentSettings.legend.override')}</span>
            <span><i className="agent-settings-legend__dot agent-settings-legend__dot--inherit" aria-hidden="true" />{t('configuration:agentSettings.legend.inherit')}</span>
          </span>
        </div>
        {roles.map((role) => {
          const roleShort = t(`configuration:agentSettings.roles.short.${role}`)
          const providerResolution = resolveSelection(form.roleProviders[role], form.provider)
          const effortResolution = resolveSelection(form.roleEfforts[role], form.effort)
          const timeoutResolution = resolveTimeoutSelection(form.roleTaskTimeouts[role], form.taskTimeout, t('configuration:agentSettings.effective.sources.system'))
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
                <div className="agent-role-control agent-role-control--agent">
                  <CapsuleSelect
                    label={t('configuration:agentSettings.controls.roleAgent', { role: roleShort })}
                    value={form.roleProviders[role]}
                    options={agentOptions}
                    onChange={(value) => setRoleProvider(role, value)}
                    disabled={capabilitiesFailed}
                    reasonText={reasonText}
                  />
                </div>
                <div className="agent-role-control agent-role-control--effort">
                  <CapsuleSelect
                    label={t('configuration:agentSettings.controls.roleEffort', { role: roleShort })}
                    value={form.roleEfforts[role]}
                    options={effortOptions}
                    onChange={(value) => setRoleEffort(role, value)}
                    leadingIcon={<BrainIcon />}
                  />
                </div>
                <TimeoutInput
                  ariaLabel={t('configuration:agentSettings.controls.roleTimeout', { role: roleShort })}
                  placeholder={timeoutPlaceholder}
                  unit={timeoutUnit}
                  errorText={timeoutError}
                  value={form.roleTaskTimeouts[role].input}
                  invalid={!isTimeoutInputValid(form.roleTaskTimeouts[role].input)}
                  onChange={(value) => setRoleTaskTimeout(role, value)}
                />
              </div>
              <div className="agent-role-effective">
                <div className="agent-role-effective__capsules">
                  <span className={chipClass(providerResolution.source)} title={sourceLabel(providerResolution.source)}>
                    {providerResolution.value ? <AgentIcon provider={providerResolution.value} /> : null}
                    {providerLabel}
                  </span>
                  <span className={chipClass(effortResolution.source)} title={sourceLabel(effortResolution.source)}>
                    {effortLabel}
                  </span>
                  <span className={chipClass(timeoutResolution.source)} title={sourceLabel(timeoutResolution.source)}>
                    {timeoutResolution.value}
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
