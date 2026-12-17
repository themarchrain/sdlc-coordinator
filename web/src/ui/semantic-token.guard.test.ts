import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const sourceRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function sourceFiles(dir: string): string[] {
  const files: string[] = []
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      if (entry.name === 'themes') continue
      files.push(...sourceFiles(full))
      continue
    }
    if (/\.(test|spec)\.(ts|tsx)$/.test(entry.name)) continue
    if (/\.(ts|tsx)$/.test(entry.name)) files.push(full)
  }
  return files
}

describe('semantic CSS token guard', () => {
  it('never references camelCase design-token names as CSS variables in components', () => {
    const findings: string[] = []
    for (const file of sourceFiles(sourceRoot)) {
      const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/)
      lines.forEach((line, index) => {
        const match = line.match(/var\(--[a-z]+[A-Z][^)]*\)/)
        if (match) findings.push(`${path.relative(sourceRoot, file)}:${index + 1}: ${match[0]}`)
      })
    }
    expect(findings).toEqual([])
  })
})
