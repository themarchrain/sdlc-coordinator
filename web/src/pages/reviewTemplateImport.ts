import { unzipSync } from 'fflate'

import type { ReviewTemplateFile } from '../api/types'
import { uiText } from '../i18n'

export const maxTemplateArchiveBytes = 8 << 20
const maxArchiveEntries = 512
const maxArchiveUncompressedBytes = 8 << 20
const maxTemplateFiles = 64
const maxTemplateFileBytes = 1 << 20
const maxTemplateBundleBytes = 4 << 20
const maxTemplateCodePoints = 200_000
const maxTemplateSegments = 8
const maxTemplateSegmentRunes = 128

const reservedNames = new Set([
  'CON', 'PRN', 'AUX', 'NUL',
  'COM1', 'COM2', 'COM3', 'COM4', 'COM5', 'COM6', 'COM7', 'COM8', 'COM9',
  'LPT1', 'LPT2', 'LPT3', 'LPT4', 'LPT5', 'LPT6', 'LPT7', 'LPT8', 'LPT9',
])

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
    reader.onerror = () => reject(reader.error ?? new Error(uiText('reviewTemplates:import.readFileFailed')))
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

function validSegmentRune(rune: string): boolean {
  if (/^[A-Za-z0-9._ -]$/.test(rune)) return true
  return /^[\p{L}\p{N}\p{M}]$/u.test(rune)
}

function validateTemplatePath(path: string): string | undefined {
  if (path === 'SKILL.md') return undefined
  const segments = path.split('/')
  if (segments.length > maxTemplateSegments) {
    return uiText('reviewTemplates:import.pathSegmentLimit', { path, max: maxTemplateSegments })
  }
  for (const segment of segments) {
    if (segment === '' || segment === '.' || segment === '..') {
      return uiText('reviewTemplates:import.pathInvalidSegment', { path })
    }
    if ([...segment].length > maxTemplateSegmentRunes) {
      return uiText('reviewTemplates:import.pathSegmentLength', { path, max: maxTemplateSegmentRunes })
    }
    if (segment.startsWith(' ') || segment.endsWith(' ') || segment.endsWith('.')) {
      return uiText('reviewTemplates:import.pathInvalidSegment', { path })
    }
    const stem = segment.split('.')[0] ?? segment
    if (reservedNames.has(stem.toUpperCase())) {
      return uiText('reviewTemplates:import.pathReserved', { path })
    }
    for (const rune of segment) {
      if (!validSegmentRune(rune)) {
        return uiText('reviewTemplates:import.pathIllegalChar', { path })
      }
    }
  }
  return undefined
}

function validateTemplateFiles(files: ReviewTemplateFile[]): void {
  if (!files.some((file) => file.path === 'SKILL.md')) {
    throw new Error(uiText('reviewTemplates:import.missingSkill'))
  }
  if (files.length > maxTemplateFiles) {
    throw new Error(uiText('reviewTemplates:import.fileCountLimit', { count: files.length, max: maxTemplateFiles }))
  }
  let totalBytes = 0
  let totalCodePoints = 0
  for (const file of files) {
    const pathError = validateTemplatePath(file.path)
    if (pathError) throw new Error(pathError)
    const fileBytes = new TextEncoder().encode(file.content).length
    if (fileBytes > maxTemplateFileBytes) {
      throw new Error(uiText('reviewTemplates:import.fileTooLarge', { path: file.path }))
    }
    totalBytes += fileBytes
    totalCodePoints += Array.from(file.content).length
  }
  if (totalBytes > maxTemplateBundleBytes) {
    throw new Error(uiText('reviewTemplates:import.bundleTooLarge'))
  }
  if (totalCodePoints > maxTemplateCodePoints) {
    throw new Error(uiText('reviewTemplates:import.codePointsLimit'))
  }
}

async function collectTemplateFiles(entries: ImportEntry[], initialSkipped: string[] = []): Promise<TemplateImportResult> {
  const skipped: string[] = [...initialSkipped]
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
    throw new Error(uiText('reviewTemplates:import.noRoot'))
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
  validateTemplateFiles(files)
  return { files, skipped }
}

export async function readTemplateArchive(file: File): Promise<TemplateImportResult> {
  if (!file.name.toLowerCase().endsWith('.zip')) {
    throw new Error(uiText('reviewTemplates:import.notZip'))
  }
  if (file.size > maxTemplateArchiveBytes) {
    throw new Error(uiText('reviewTemplates:import.archiveTooLarge'))
  }
  const bytes = await readBlobBytes(file)
  if (!hasZipSignature(bytes)) {
    throw new Error(uiText('reviewTemplates:import.invalidZip'))
  }
  let entries: Record<string, Uint8Array>
  const skippedJunk: string[] = []
  let exceeded: string | undefined
  let entryCount = 0
  let totalBytes = 0
  try {
    entries = unzipSync(bytes, {
      filter: (entry) => {
        if (entry.name.endsWith('/')) return false
        if (isJunkPath(entry.name)) {
          skippedJunk.push(entry.name)
          return false
        }
        entryCount += 1
        if (entryCount > maxArchiveEntries) {
          exceeded = uiText('reviewTemplates:import.entryCountLimit', { max: maxArchiveEntries })
          return false
        }
        if (entry.originalSize > maxTemplateFileBytes) {
          exceeded = uiText('reviewTemplates:import.entryTooLarge', { name: entry.name })
          return false
        }
        totalBytes += entry.originalSize
        if (totalBytes > maxArchiveUncompressedBytes) {
          exceeded = uiText('reviewTemplates:import.archiveExpandedTooLarge')
          return false
        }
        return true
      },
    })
  } catch {
    throw new Error(uiText('reviewTemplates:import.unzipFailed'))
  }
  if (exceeded) throw new Error(exceeded)

  const importEntries: ImportEntry[] = []
  for (const [path, content] of Object.entries(entries)) {
    importEntries.push({ path, read: () => Promise.resolve(content) })
  }
  return collectTemplateFiles(importEntries, skippedJunk)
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
