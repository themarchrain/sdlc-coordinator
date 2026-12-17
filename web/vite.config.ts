import { execFileSync } from 'node:child_process'
import { defineConfig } from 'vitest/config'
import type { Plugin } from 'vite'
import react from '@vitejs/plugin-react'

function readBuildCommit(): string | null {
  try {
    return execFileSync('git', ['rev-parse', '--short=8', 'HEAD'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim() || null
  } catch {
    const sha = process.env.GITHUB_SHA ?? process.env.CI_COMMIT_SHA
    return sha ? sha.slice(0, 8) : null
  }
}

const build = { commit: readBuildCommit(), time: new Date().toISOString() }

function adminBaseRedirect(): Plugin {
  return {
    name: 'admin-base-redirect',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = (req as { url?: string }).url ?? ''
        // Vite base is /admin/; bare /admin (often with ?repository_id=...) must redirect
        // or the dev server suggests /admin/admin and the SPA never loads.
        if (url === '/admin' || url.startsWith('/admin?')) {
          const tail = url === '/admin' ? '' : url.slice('/admin'.length)
          res.statusCode = 301
          res.setHeader('Location', `/admin/${tail}`)
          res.end()
          return
        }
        next()
      })
    },
  }
}

export default defineConfig({
  base: '/admin/',
  define: { __BUILD__: JSON.stringify(build) },
  plugins: [react(), adminBaseRedirect()],
  build: {
    rollupOptions: {
      output: {
        // antd 组件由 Rollup 按引用图拆到各路由 chunk；强制合并成单一 antd chunk
        // 会把所有页面用到的组件都拉进首屏 modulepreload。
        manualChunks(id) {
          const file = id.replace(/\\/g, '/')
          if (!file.includes('/node_modules/')) return
          if (/\/node_modules\/(react|react-dom|react-router|react-router-dom|scheduler)\//.test(file)) return 'react-vendor'
        },
      },
    },
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: './src/test/setup.ts',
    css: true,
    // jsdom+antd 每线程各自引导,按核数并发会打满开发机;串行 + 线程封顶 2。
    fileParallelism: false,
    poolOptions: { threads: { minThreads: 1, maxThreads: 2 } },
  },
})
