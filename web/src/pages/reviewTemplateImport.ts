import { unzipSync } from 'fflate'

import type { ReviewTemplateFile } from '../api/types'

export const maxTemplateArchiveBytes = 8 << 20

const zipSignatures = [
  [0x50, 0x4b, 0x03, 0x04],
  [0x50, 0x4b, 0x05, 0x06],
  [0x50, 0x4b, 0x07, 0x08],
]

// Mirrors the backend skill bundle junk rules.
const junkNames = new Set([
  '__macosx',
  'node_modules',
  '__pycache__',
  'thumbs.db',
  'ehthumbs.db',
  'desktop.ini',
  '$recycle.bin',
  'system volume information',
])

export type TemplateImportResult = {
  files: ReviewTemplateFile[]
  skipped: string[]
}

type ImportEntry = {
  path: string
  read: () => Promise<Uint8Array>
}

function readBlobBytes(blob: Blob): Promise<Uint8Array> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer))
    reader.onerror = () => reject(reader.error ?? new Error('读取文件失败'))
    reader.readAsArrayBuffer(blob)
  })
}

function hasZipSignature(bytes: Uint8Array): boolean {
  if (bytes.length < 4) return false
  return zipSignatures.some((signature) => signature.every((byte, index) => bytes[index] === byte))
}

export function isJunkPath(path: string): boolean {
  return path.split('/').some((segment) => {
    const lowered = segment.toLowerCase()
    return segment === '' ||
      lowered.startsWith('.') ||
      junkNames.has(lowered) ||
      lowered.endsWith('~') ||
      lowered.endsWith('.pyc') ||
      lowered.endsWith('.pyo')
  })
}

export function findTemplateRoot(paths: string[]): string | undefined {
  if (paths.includes('SKILL.md')) return ''
  const roots = new Set<string>()
  for (const path of paths) {
    const parts = path.split('/')
    if (parts.length === 2 && parts[1] === 'SKILL.md') roots.add(parts[0])
  }
  return roots.size === 1 ? `${[...roots][0]}/` : undefined
}

function decodeUtf8(bytes: Uint8Array): string | undefined {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    return undefined
  }
}

function compareTemplatePaths(left: string, right: string): number {
  if (left === right) return 0
  return left < right ? -1 : 1
}

async function collectTemplateFiles(entries: ImportEntry[]): Promise<TemplateImportResult> {
  const skipped: string[] = []
  const candidates: ImportEntry[] = []
  for (const entry of entries) {
    if (isJunkPath(entry.path)) {
      skipped.push(entry.path)
    } else {
      candidates.push(entry)
    }
  }
  const root = findTemplateRoot(candidates.map((entry) => entry.path))
  if (root === undefined) {
    throw new Error('未在根目录或第一层目录中找到 SKILL.md')
  }

  const files: ReviewTemplateFile[] = []
  for (const entry of candidates) {
    if (!entry.path.startsWith(root)) {
      skipped.push(entry.path)
      continue
    }
    const content = decodeUtf8(await entry.read())
    if (content === undefined) {
      skipped.push(entry.path)
      continue
    }
    files.push({ path: entry.path.slice(root.length), content })
  }
  files.sort((left, right) => compareTemplatePaths(left.path, right.path))
  return { files, skipped }
}

export async function readTemplateArchive(file: File): Promise<TemplateImportResult> {
  if (!file.name.toLowerCase().endsWith('.zip')) {
    throw new Error('仅支持 .zip 压缩包')
  }
  if (file.size > maxTemplateArchiveBytes) {
    throw new Error('压缩包超过 8 MiB 上限')
  }
  const bytes = await readBlobBytes(file)
  if (!hasZipSignature(bytes)) {
    throw new Error('文件内容不是有效的 ZIP 压缩包')
  }
  let entries: Record<string, Uint8Array>
  try {
    entries = unzipSync(bytes)
  } catch {
    throw new Error('压缩包内容无法解压')
  }

  const importEntries: ImportEntry[] = []
  for (const [path, content] of Object.entries(entries)) {
    if (path.endsWith('/')) continue
    importEntries.push({ path, read: () => Promise.resolve(content) })
  }
  return collectTemplateFiles(importEntries)
}

export async function readTemplateFolder(
  files: File[],
  relativePath: (file: File) => string,
): Promise<TemplateImportResult> {
  return collectTemplateFiles(files.map((file) => ({
    path: relativePath(file),
    read: () => readBlobBytes(file),
  })))
}
