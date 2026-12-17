import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'

const webRoot = path.resolve(__dirname, '../..')
const read = (file: string) => fs.readFileSync(path.join(webRoot, file), 'utf8')

describe('route code splitting', () => {
  it('loads admin pages through react lazy boundaries', () => {
    const app = read('src/app/App.tsx')
    expect(app).toContain("lazy(() => import('../pages/TasksPage')")
    expect(app).toContain("lazy(() => import('../pages/ReviewTemplatesPage')")
    expect(app).toContain("lazy(() => import('../portal/PortalApp')")
    expect(app).toContain("lazy(() => import('../superadmin/SuperAdminApp')")
    expect(app).toContain('<Suspense')
    expect(app).not.toMatch(/import \{ TasksPage \} from '\.\.\/pages\/TasksPage'/)
    expect(app).not.toMatch(/import \{ ReviewTemplatesPage \}/)
  })

  it('loads portal and superadmin pages on demand', () => {
    const portal = read('src/portal/PortalApp.tsx')
    expect(portal).toContain("lazy(() => import('./PortalRegisterPage')")
    expect(portal).toContain("lazy(() => import('./SelectTenantPage')")
    expect(portal).toContain("lazy(() => import('./PortalChangePasswordPage')")
    expect(portal).toContain('<Suspense')

    const superadmin = read('src/superadmin/SuperAdminApp.tsx')
    expect(superadmin).toContain("lazy(() => import('./TenantsPage')")
    expect(superadmin).toContain("lazy(() => import('./TenantDetailPage')")
    expect(superadmin).toContain("lazy(() => import('./AuditLogPage')")
    expect(superadmin).toContain('<Suspense')
  })

  it('splits the react vendor chunk from route chunks', () => {
    const config = read('vite.config.ts')
    expect(config).toContain('manualChunks')
    expect(config).toContain("return 'react-vendor'")
  })
})
