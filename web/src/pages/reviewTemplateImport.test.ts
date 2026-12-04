import { describe, expect, it } from 'vitest'
import { strToU8, zipSync } from 'fflate'

import { readTemplateArchive } from './reviewTemplateImport'

function archiveBytes(entries: Record<string, Uint8Array>): Uint8Array {
  return zipSync(entries)
}

function archiveFile(name: string, bytes: Uint8Array): File {
  return new File([bytes], name, { type: 'application/zip' })
}

describe('readTemplateArchive', () => {
  it('keeps the entry paths when SKILL.md sits at the root', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'reference/checklist.md': strToU8('# 清单\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([
      { path: 'SKILL.md', content: '# 审查\n' },
      { path: 'reference/checklist.md', content: '# 清单\n' },
    ])
    expect(result.skipped).toEqual([])
  })

  it('strips a single wrapper folder above the template root', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'go-review/SKILL.md': strToU8('# 审查\n'),
      'go-review/reference/checklist.md': strToU8('# 清单\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([
      { path: 'SKILL.md', content: '# 审查\n' },
      { path: 'reference/checklist.md', content: '# 清单\n' },
    ])
  })

  it('keeps paths untouched when the archive has several top level entries', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'extra/notes.md': strToU8('# 备注\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files.map((entry) => entry.path)).toEqual(['SKILL.md', 'extra/notes.md'])
  })

  it('accepts an upper case extension', async () => {
    const file = archiveFile('TEMPLATE.ZIP', archiveBytes({ 'SKILL.md': strToU8('# 审查\n') }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
  })

  it('skips macOS metadata and directory entries', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'go-review/SKILL.md': strToU8('# 审查\n'),
      'go-review/reference/': new Uint8Array(0),
      '__MACOSX/go-review/SKILL.md': strToU8('# shadow\n'),
      'go-review/.DS_Store': strToU8('junk'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
    expect(result.skipped).toEqual([
      '__MACOSX/go-review/SKILL.md',
      'go-review/.DS_Store',
    ])
  })

  it('skips entries that are not valid UTF-8', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'reference/binary.png': new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0xff, 0xfe]),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
    expect(result.skipped).toEqual(['reference/binary.png'])
  })

  it('sorts imported files by path', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'pkg/reference/zeta.md': strToU8('z'),
      'pkg/SKILL.md': strToU8('s'),
      'pkg/reference/alpha.md': strToU8('a'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files.map((entry) => entry.path)).toEqual([
      'SKILL.md',
      'reference/alpha.md',
      'reference/zeta.md',
    ])
  })

  it('rejects an archive above the size limit', async () => {
    const oversized = new Uint8Array(8 * 1024 * 1024 + 1)
    oversized.set([0x50, 0x4b, 0x03, 0x04])
    const file = archiveFile('huge.zip', oversized)

    await expect(readTemplateArchive(file)).rejects.toThrow('8 MiB')
  })

  it('rejects a .zip file whose bytes are not a zip archive', async () => {
    const file = archiveFile('fake.zip', strToU8('definitely not a zip'))

    await expect(readTemplateArchive(file)).rejects.toThrow('ZIP')
  })

  it('rejects a file without the .zip extension', async () => {
    const file = archiveFile('template.tar', archiveBytes({ 'SKILL.md': strToU8('# hi\n') }))

    await expect(readTemplateArchive(file)).rejects.toThrow('.zip')
  })

  it('reports nothing imported for an empty archive', async () => {
    const file = archiveFile('empty.zip', archiveBytes({}))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([])
    expect(result.skipped).toEqual([])
  })
})
