import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import { AdminApiError, adminApi, queryString } from './client'
import { getLocaleSnapshot, initWebI18n, setLocale } from '../i18n'
import { displayRequestError } from '../i18n/requestError'

function response(body: unknown, status = 200): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

afterEach(() => vi.unstubAllGlobals())

describe('admin API client', () => {
  beforeAll(async () => {
    await initWebI18n()
  })

  beforeEach(async () => {
    await setLocale('zh-CN')
  })

  it('builds stable query strings and omits empty values', () => {
    expect(queryString({ page: 2, status: 'running', role: '', enabled: false, missing: undefined })).toBe('?page=2&status=running&enabled=false')
  })

  it('queries tasks through the same-origin admin API', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ items: [], page: 1, page_size: 20, total: 0 })))
    vi.stubGlobal('fetch', fetchMock)
    await adminApi.listTasks({ page: 1, page_size: 20, status: 'human_required' })
    expect(fetchMock).toHaveBeenCalledWith('/api/admin/tasks?page=1&page_size=20&status=human_required', expect.any(Object))
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect(new Headers(init.headers).get('Accept-Language')).toBe('zh-CN')
  })

  it('sends the current locale and forwards abort signals', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ mode: 'ready', revision: 1 })))
    vi.stubGlobal('fetch', fetchMock)
    const controller = new AbortController()
    await adminApi.configuration(controller.signal)
    await setLocale('en')
    await adminApi.configuration(controller.signal)

    const chinese = fetchMock.mock.calls[0][1] as RequestInit
    const english = fetchMock.mock.calls[1][1] as RequestInit
    expect(new Headers(chinese.headers).get('Accept-Language')).toBe('zh-CN')
    expect(new Headers(english.headers).get('Accept-Language')).toBe('en')
    expect(chinese.signal).toBe(controller.signal)
    expect(english.signal).toBe(controller.signal)
  })

  it('keeps a same-language write error across a locale round trip', async () => {
    const requestRevision = getLocaleSnapshot().revision
    const error = new AdminApiError(422, 'validation_failed', '仅支持 low、medium、high、xhigh 或 max', undefined, 'zh-CN', requestRevision)
    await setLocale('en')
    await setLocale('zh-CN')
    expect(getLocaleSnapshot().revision).toBe(requestRevision + 2)
    expect(displayRequestError(error)).toBe('仅支持 low、medium、high、xhigh 或 max')
    expect(displayRequestError(new AdminApiError(422, 'validation_failed', '仅支持 low、medium、high、xhigh 或 max', undefined, 'en', requestRevision))).toBe('请求失败')
    expect(displayRequestError(new Error('socket closed'))).toBe('请求失败')
  })

  it('queries automation metrics with window and task type filters', async () => {
    const fetchMock = vi.fn().mockResolvedValue(response({ window: '7d', task_sample_count: 0 }))
    vi.stubGlobal('fetch', fetchMock)
    await adminApi.metrics({ window: '7d', type: 'develop_from_issue' })
    expect(fetchMock).toHaveBeenCalledWith('/api/admin/metrics?window=7d&type=develop_from_issue', expect.any(Object))
  })

  it('normalizes the admin error envelope', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response({ error: { code: 'connector_unavailable', message: '连接器当前不可用', details: { retryable: true } } }, 502)))
    const error = await adminApi.probeConnector('connector-1').catch((reason: unknown) => reason)
    expect(error).toEqual(expect.objectContaining<Partial<AdminApiError>>({
      status: 502,
      code: 'connector_unavailable',
      message: '连接器当前不可用',
      locale: 'zh-CN',
    }))
    expect((error as AdminApiError).localeRevision).toBe(getLocaleSnapshot().revision)
  })

  it('only addresses a registered connector by ID', async () => {
    const fetchMock = vi.fn().mockResolvedValue(response({ request_id: 'request-1', run: { run_id: 'run-1' } }))
    vi.stubGlobal('fetch', fetchMock)
    await adminApi.triggerConnector('connector/with spaces')
    expect(fetchMock.mock.calls[0][0]).toBe('/api/admin/connectors/connector%2Fwith%20spaces/runs')
    expect(fetchMock.mock.calls[0][1]).toEqual(expect.objectContaining({ method: 'POST' }))
  })

  it('posts effect retry by effect ID without exposing its dedupe key', async () => {
    const fetchMock = vi.fn().mockResolvedValue(response({ effect_id: 'effect-1', status: 'pending' }, 202))
    vi.stubGlobal('fetch', fetchMock)
    await adminApi.retryEffect('effect:1')
    expect(fetchMock.mock.calls[0][0]).toBe('/api/admin/effects/effect%3A1/retry')
  })

  it('loads recovery eligibility and posts the recovery command with encoded task IDs', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(response({ task_id: 'task/one', eligible: true, block_revision: 'revision-1', safety_blockers: [] }))
      .mockResolvedValueOnce(response({ replayed: false, recovery: { recovery_id: 'r1' }, task: { task_id: 'task/one' } }))
    vi.stubGlobal('fetch', fetchMock)

    await adminApi.taskRecovery('task/one')
    await adminApi.recoverTask('task/one', { request_id: 'req-1', block_revision: 'revision-1', reason: 'retry', acknowledge_unknown_risk: false })

    expect(fetchMock.mock.calls[0][0]).toBe('/api/admin/tasks/task%2Fone/recovery')
    expect(fetchMock.mock.calls[1][0]).toBe('/api/admin/tasks/task%2Fone/recovery')
    expect(fetchMock.mock.calls[1][1]).toEqual(expect.objectContaining({ method: 'POST' }))
    expect(JSON.parse(String(fetchMock.mock.calls[1][1].body))).toEqual({ request_id: 'req-1', block_revision: 'revision-1', reason: 'retry', acknowledge_unknown_risk: false })
  })

  it('uses the coordinator configuration management contract', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ mode: 'setup_pending', revision: 0 })))
    vi.stubGlobal('fetch', fetchMock)

    await adminApi.configurationStatus()
    await adminApi.configuration()
    await adminApi.validateConfiguration({ config: {} } as never)
    await adminApi.updateConfiguration({ config: {} } as never)
    await adminApi.restartConfiguration()

    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
      '/api/admin/configuration/status',
      '/api/admin/configuration',
      '/api/admin/configuration/validate',
      '/api/admin/configuration',
      '/api/admin/configuration/restart',
    ])
    expect(fetchMock.mock.calls[2][1]).toEqual(expect.objectContaining({ method: 'POST' }))
    expect(fetchMock.mock.calls[3][1]).toEqual(expect.objectContaining({ method: 'PUT' }))
    expect(fetchMock.mock.calls[4][1]).toEqual(expect.objectContaining({ method: 'POST' }))
  })

  it('reads configuration revision history and posts restore with the expected revision', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ revisions: [], total: 0, page: 1, page_size: 20 })))
    vi.stubGlobal('fetch', fetchMock)

    await adminApi.configurationRevisions({ page: 2, page_size: 20 })
    await adminApi.restoreConfiguration({ revision: 1, expected_revision: 3 })

    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
      '/api/admin/configuration/revisions?page=2&page_size=20',
      '/api/admin/configuration/restore',
    ])
    expect(fetchMock.mock.calls[1][1]).toEqual(expect.objectContaining({ method: 'POST' }))
    expect(JSON.parse(String(fetchMock.mock.calls[1][1].body))).toEqual({ revision: 1, expected_revision: 3 })
  })

  it('addresses hot settings by key and sends the value as text', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ items: [], key: 'scheduler.paused', value: 'true' })))
    vi.stubGlobal('fetch', fetchMock)

    await adminApi.listSettings()
    await adminApi.updateSetting('scheduler.paused', 'true')
    await adminApi.updateSetting('orchestrator.artifact_retention', '72h')
    await adminApi.resetSetting('scheduler.paused')

    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
      '/api/admin/settings',
      '/api/admin/settings/scheduler.paused',
      '/api/admin/settings/orchestrator.artifact_retention',
      '/api/admin/settings/scheduler.paused',
    ])
    expect(fetchMock.mock.calls[1][1]).toEqual(expect.objectContaining({ method: 'PUT', body: JSON.stringify({ value: 'true' }) }))
    expect(fetchMock.mock.calls[2][1]).toEqual(expect.objectContaining({ method: 'PUT', body: JSON.stringify({ value: '72h' }) }))
    expect(fetchMock.mock.calls[3][1]).toEqual(expect.objectContaining({ method: 'DELETE' }))
  })

  it('uses the person directory and transient GitLab lookup contracts', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ items: [], page: 1, page_size: 20, total: 0 })))
    vi.stubGlobal('fetch', fetchMock)

    await adminApi.listPeople({ q: 'alice', enabled: true, page: 1, page_size: 20 })
    await adminApi.lookupCodeHostIdentity({
      provider: 'gitlab', base_url: 'https://gitlab.example.com', token: 'temporary-token', email: 'user@example.com', username: '',
    })
    await adminApi.lookupCodeHostIdentities({
      provider: 'gitlab', base_url: 'https://gitlab.example.com', token: 'temporary-token',
    })

    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
      '/api/admin/people?q=alice&enabled=true&page=1&page_size=20',
      '/api/admin/people/codehost-identities/lookup',
      '/api/admin/people/codehost-identities/lookup-batch',
    ])
    expect(fetchMock.mock.calls[1][1]).toEqual(expect.objectContaining({ method: 'POST' }))
    expect(fetchMock.mock.calls[2][1]).toEqual(expect.objectContaining({ method: 'POST' }))
  })

  it('uses the registered repository admin contract and never puts a token in the URL', async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(response({ items: [] })))
    vi.stubGlobal('fetch', fetchMock)

    await adminApi.listRepositories()
    await adminApi.getRepository('repo_a')
    await adminApi.createRepository({
      display_name: 'Coordinator',
provider: 'gitlab',
base_url: 'https://gitlab.example.com',
      path_with_namespace: 'group/coordinator',
      token: 'repo-token-value',
      token_scope_attested: true,
      webhook_secret: 'repo-hook-secret',
    })
    await adminApi.patchRepository('repo_a', { display_name: 'Coordinator',
provider: 'gitlab',
base_url: 'https://gitlab.example.com', token: 'rotated-token' })
    await adminApi.disableRepository('repo_a')
    await adminApi.enableRepository('repo_a')
    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
      '/api/admin/repositories',
      '/api/admin/repositories/repo_a',
      '/api/admin/repositories',
      '/api/admin/repositories/repo_a',
      '/api/admin/repositories/repo_a/disable',
      '/api/admin/repositories/repo_a/enable',
    ])
    expect(fetchMock.mock.calls.every((call) => !String(call[0]).includes('repo-token-value'))).toBe(true)
    expect(fetchMock.mock.calls.every((call) => !String(call[0]).includes('rotated-token'))).toBe(true)
    expect(JSON.parse(String(fetchMock.mock.calls[2][1].body))).toEqual(expect.objectContaining({
      token: 'repo-token-value',
      token_scope_attested: true,
    }))
    expect(fetchMock.mock.calls[2][1]).toEqual(expect.objectContaining({ method: 'POST' }))
    expect(fetchMock.mock.calls[3][1]).toEqual(expect.objectContaining({ method: 'PATCH' }))
    expect(fetchMock.mock.calls[4][1]).toEqual(expect.objectContaining({ method: 'POST' }))
    expect(fetchMock.mock.calls[5][1]).toEqual(expect.objectContaining({ method: 'POST' }))
  })
})
