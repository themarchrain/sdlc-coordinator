import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { adminApi } from '../api/client'
import { portalApi, type PortalSessionPayload } from '../api/portal'
import type { Overview } from '../api/types'
import { App } from './App'

afterEach(() => vi.restoreAllMocks())

const tenantAdminSession: PortalSessionPayload = {
  user: { id: 2, username: 'ta-acme', role: 'user', must_change_password: false },
  scope: { kind: 'tenant', role: 'tenant_admin' },
}

const memberSession: PortalSessionPayload = {
  user: { id: 3, username: 'member-acme', role: 'user', must_change_password: false },
  scope: { kind: 'tenant', role: 'member' },
}

const superAdminSession: PortalSessionPayload = {
  user: { id: 1, username: 'root', role: 'super_admin', must_change_password: false },
  scope: { kind: 'super_admin', role: 'super_admin' },
}

const overview: Overview = {
  task_counts: {},
  repository_count: 0,
  active_run_count: 0,
  blocked_task_count: 0,
  pending_effect_count: 0,
  generated_at: '2026-12-03T00:00:00Z',
} as unknown as Overview

function mockShell(statusEnabled: boolean | undefined, session: PortalSessionPayload = tenantAdminSession) {
  vi.spyOn(portalApi, 'session').mockResolvedValue(session)
  vi.spyOn(adminApi, 'configurationStatus').mockResolvedValue({
    mode: 'ready', revision: 2, source: 'ui',
    ...(statusEnabled === undefined ? {} : { review_templates_enabled: statusEnabled }),
  })
  vi.spyOn(adminApi, 'listRepositories').mockResolvedValue({ items: [] })
  vi.spyOn(adminApi, 'overview').mockResolvedValue(overview)
  vi.spyOn(adminApi, 'metrics').mockResolvedValue({
    window: '24h', task_type: '', total_tasks: 0, status_counts: {}, generated_at: '2026-12-03T00:00:00Z',
  } as never)
  vi.spyOn(adminApi, 'listConnectors').mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20 })
  vi.spyOn(portalApi, 'superListTenants').mockResolvedValue({ tenants: [] })
  return vi.spyOn(adminApi, 'listReviewTemplates').mockResolvedValue({ items: [] })
}

describe('review template page gating', () => {
  it('hides the entry and redirects when the switch field is missing', async () => {
    const listTemplates = mockShell(undefined)

    render(<MemoryRouter initialEntries={['/review-templates']}><App /></MemoryRouter>)

    expect(await screen.findByText('Coordinator')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /审查模板/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /新建模板/ })).not.toBeInTheDocument()
    expect(listTemplates).not.toHaveBeenCalled()
  })

  it('shows the page and menu entry for tenant admins when the switch is on', async () => {
    const listTemplates = mockShell(true)

    render(<MemoryRouter initialEntries={['/review-templates']}><App /></MemoryRouter>)

    expect(await screen.findByRole('button', { name: /新建模板/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /审查模板/ })).toHaveAttribute('href', '/review-templates')
    await waitFor(() => expect(listTemplates).toHaveBeenCalled())
  })

  it('redirects members even when the switch is on', async () => {
    const listTemplates = mockShell(true, memberSession)

    render(<MemoryRouter initialEntries={['/review-templates']}><App /></MemoryRouter>)

    expect(await screen.findByText('Coordinator')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /审查模板/ })).not.toBeInTheDocument()
    expect(listTemplates).not.toHaveBeenCalled()
  })

  it('redirects super admins without support access even when the switch is on', async () => {
    const listTemplates = mockShell(true, superAdminSession)

    render(<MemoryRouter initialEntries={['/review-templates']}><App /></MemoryRouter>)

    const home = await screen.findByRole('link', { name: /系统总览/ })
    await waitFor(() => expect(home).toHaveAttribute('aria-current', 'page'))
    expect(listTemplates).not.toHaveBeenCalled()
  })

  it('allows super admins in an active support session when the switch is on', async () => {
    const listTemplates = mockShell(true, {
      ...superAdminSession,
      support: { active: true, reason: '验收', entered_at: '2026-12-03T00:00:00Z' },
    })

    render(<MemoryRouter initialEntries={['/review-templates']}><App /></MemoryRouter>)

    expect(await screen.findByRole('button', { name: /新建模板/ })).toBeInTheDocument()
    await waitFor(() => expect(listTemplates).toHaveBeenCalled())
  })
})
