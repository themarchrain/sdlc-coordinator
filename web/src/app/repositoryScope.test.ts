import { describe, expect, it } from 'vitest'

import { supportsRepositoryScope } from './repositoryScope'

describe('repositoryScope', () => {
  it.each(['/tasks', '/explorer'])('supports %s for every role', (pathname) => {
    expect(supportsRepositoryScope(pathname, 'member')).toBe(true)
    expect(supportsRepositoryScope(pathname, 'tenant_admin')).toBe(true)
    expect(supportsRepositoryScope(pathname, 'super_admin')).toBe(true)
  })

  it('supports the overview only for tenant admins', () => {
    expect(supportsRepositoryScope('/', 'tenant_admin')).toBe(true)
    expect(supportsRepositoryScope('/', 'member')).toBe(false)
    expect(supportsRepositoryScope('/', 'super_admin')).toBe(false)
  })

  it('rejects pages that do not consume repository_id', () => {
    for (const pathname of ['/requirements', '/repositories', '/people', '/operations', '/connectors', '/agents', '/super-admin/tenants']) {
      expect(supportsRepositoryScope(pathname, 'tenant_admin')).toBe(false)
    }
  })

  it('normalizes trailing slashes', () => {
    expect(supportsRepositoryScope('/tasks/', 'member')).toBe(true)
    expect(supportsRepositoryScope('//', 'tenant_admin')).toBe(true)
  })
})
