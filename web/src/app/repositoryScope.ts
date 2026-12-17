import type { WorkspaceRole } from './workspaceSession'

export function supportsRepositoryScope(pathname: string, role: WorkspaceRole): boolean {
  const normalized = pathname.replace(/\/+$/, '') || '/'
  if (normalized === '/tasks' || normalized === '/explorer') return true
  return normalized === '/' && role === 'tenant_admin'
}
