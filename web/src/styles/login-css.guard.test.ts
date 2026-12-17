import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const stylesRoot = path.dirname(fileURLToPath(import.meta.url))

describe('legacy login styles guard', () => {
  it('keeps removed login selectors and tokens out of index.css', () => {
    const css = fs.readFileSync(path.join(stylesRoot, 'index.css'), 'utf8')
    expect(css).not.toMatch(/--login-|\.login-page/)
  })
})
