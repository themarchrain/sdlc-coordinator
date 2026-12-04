import { unzipSync } from 'fflate'

import type { ReviewTemplateFile } from '../api/types'

export const maxTemplateArchiveBytes = 8 << 20

const zipSignatures = [
  [0x50, 0x4b, 0x03, 0x04],
  [0x50, 0x4b, 0x05, 0x06],
  [0x50, 0x4b, 0x07, 0x08],
]

export type TemplateImportResult = {
  files: ReviewTemplateFile[]
  skipped: string[]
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

function isIgnoredPath(path: string): boolean {
  return path.split('/').some((segment) => segment === '' || segment === '__MACOSX' || segment.startsWith('.'))
}

function decodeUtf8(bytes: Uint8Array): string | undefined {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    return undefined
  }
}

export function singleTopLevelPrefix(paths: string[]): string {
  const roots = new Set(paths.map((path) => path.split('/')[0]))
  return roots.size === 1 && paths.every((path) => path.includes('/')) ? `${[...roots][0]}/` : ''
}

export function compareTemplatePaths(left: string, right: string): number {
  if (left === right) return 0
  return left < right ? -1 : 1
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

  const skipped: string[] = []
  const candidates: Array<{ path: string; content: Uint8Array }> = []
  for (const [path, content] of Object.entries(entries)) {
    if (path.endsWith('/')) continue
    if (isIgnoredPath(path)) {
      skipped.push(path)
      continue
    }
    candidates.push({ path, content })
  }
  const prefix = singleTopLevelPrefix(candidates.map((entry) => entry.path))

  const files: ReviewTemplateFile[] = []
  for (const entry of candidates) {
    const path = entry.path.slice(prefix.length)
    if (!path) {
      skipped.push(entry.path)
      continue
    }
    const content = decodeUtf8(entry.content)
    if (content === undefined) {
      skipped.push(entry.path)
      continue
    }
    files.push({ path, content })
  }
  files.sort((left, right) => compareTemplatePaths(left.path, right.path))
  return { files, skipped }
}
