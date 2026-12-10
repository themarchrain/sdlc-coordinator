import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import * as ts from 'typescript'
import { describe, expect, it } from 'vitest'

type Finding = { file: string; line: number; column: number; text: string }

type AllowedCopy = { file: string; text: string; reason: string }

const CJK_COPY = /[\u3000-\u303f\u4e00-\u9fff\uff00-\uffef]/

const allowedCopy: AllowedCopy[] = [
  {
    file: 'web/src/pages/ReviewTemplatesPage.tsx',
    text: '# 审查方法\n\n',
    reason: 'Seed body for a new template; template bodies are user content and are never translated.',
  },
]

function collectFiles(root: string): string[] {
  const files: string[] = []
  const walk = (dir: string) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (entry.name === 'node_modules' || entry.name === '.git') continue
      const full = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        if (entry.name === 'test') continue
        if (entry.name === 'locales' && path.basename(dir) === 'i18n') continue
        walk(full)
        continue
      }
      if (/\.(test|spec)\.(ts|tsx)$/.test(entry.name)) continue
      if (!/\.(ts|tsx|json)$/.test(entry.name)) continue
      files.push(full)
    }
  }
  walk(root)
  return files
}

function positionOf(source: ts.SourceFile, start: number) {
  const position = source.getLineAndCharacterOfPosition(start)
  return { line: position.line + 1, column: position.character + 1 }
}

function scanTypeScript(file: string, text: string): Finding[] {
  const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, file.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS)
  const findings: Finding[] = []
  const add = (start: number, value: string) => {
    findings.push({ file: path.basename(file), ...positionOf(source, start), text: value })
  }
  const visit = (node: ts.Node) => {
    if (ts.isJsxText(node)) {
      const value = node.text.trim()
      if (CJK_COPY.test(value)) add(node.getStart(source), value)
    } else if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
      if (CJK_COPY.test(node.text)) add(node.getStart(source), node.text)
    } else if (ts.isTemplateHead(node) || ts.isTemplateMiddle(node) || ts.isTemplateTail(node)) {
      if (CJK_COPY.test(node.text)) add(node.getStart(source), node.text)
    }
    ts.forEachChild(node, visit)
  }
  visit(source)
  return findings
}

function scanJson(file: string, text: string): Finding[] {
  const source = ts.parseJsonText(file, text)
  const findings: Finding[] = []
  const visit = (node: ts.Node) => {
    if (ts.isStringLiteral(node) && CJK_COPY.test(node.text)) {
      findings.push({ file: path.basename(file), ...positionOf(source, node.getStart(source)), text: node.text })
    }
    ts.forEachChild(node, visit)
  }
  visit(source)
  return findings
}

function scanTree(root: string): Finding[] {
  const findings: Finding[] = []
  for (const full of collectFiles(root)) {
    const text = fs.readFileSync(full, 'utf8')
    const relative = path.relative(root, full).split(path.sep).join('/')
    const scanned = full.endsWith('.json') ? scanJson(full, text) : scanTypeScript(full, text)
    findings.push(...scanned.map((finding) => ({ ...finding, file: relative })))
  }
  return findings
}

function applyAllowlist(findings: Finding[], allowed: AllowedCopy[]): Finding[] {
  const exact = new Set(allowed.map((entry) => `${entry.file}\u0000${entry.text}`))
  return findings.filter((finding) => !exact.has(`${finding.file}\u0000${finding.text}`))
}

function formatFinding(finding: Finding) {
  return `${finding.file}:${finding.line}:${finding.column} ${finding.text}`
}

function testDirectory() {
  const meta = import.meta as ImportMeta & { dirname?: string }
  if (meta.dirname) return meta.dirname
  const url = new URL(import.meta.url)
  if (url.protocol === 'file:') return path.dirname(fileURLToPath(url))
  return path.dirname(decodeURIComponent(url.pathname).replace(/^\/([A-Za-z]:)/, '$1'))
}

function repositoryRoot() {
  return path.resolve(testDirectory(), '../../..')
}

describe('copy guard', () => {
  it('reports JSX copy and JSON labels but ignores comments', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'copy-guard-'))
    fs.writeFileSync(path.join(dir, 'Demo.tsx'), 'export function Demo() {\n  // 注释不应命中\n  return <div>硬编码界面</div>\n}\n')
    fs.writeFileSync(path.join(dir, 'state.json'), '{\n  "nodes": [\n    { "label": "状态标签" }\n  ]\n}\n')

    const findings = scanTree(dir)

    expect(findings.some((finding) => finding.text === '硬编码界面')).toBe(true)
    expect(findings.some((finding) => finding.text === '状态标签')).toBe(true)
    expect(findings.some((finding) => finding.text.includes('注释'))).toBe(false)
  })

  it('suppresses only the exact allowed literal at the exact path', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'copy-guard-'))
    fs.writeFileSync(path.join(dir, 'Allowed.tsx'), "export const keep = '需要保留'\n")

    expect(scanTree(dir)).toHaveLength(1)
    expect(applyAllowlist(scanTree(dir), [{ file: 'Allowed.tsx', text: '需要保留', reason: 'fixture' }])).toHaveLength(0)
    expect(applyAllowlist(scanTree(dir), [{ file: 'Other.tsx', text: '需要保留', reason: 'fixture' }])).toHaveLength(1)
  })

  it('keeps interface copy out of browser source files', () => {
    const srcRoot = path.join(repositoryRoot(), 'web', 'src')
    const findings = applyAllowlist(scanTree(srcRoot).map((finding) => ({ ...finding, file: `web/src/${finding.file}` })), allowedCopy)

    expect(findings.map(formatFinding)).toEqual([])
  })
})
