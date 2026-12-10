import { describe, expect, it } from 'vitest'
import { strToU8, zipSync } from 'fflate'

import { setLocale } from '../i18n'
import { findTemplateRoot, readTemplateArchive, readTemplateFolder } from './reviewTemplateImport'

function archiveBytes(entries: Record<string, Uint8Array>): Uint8Array {
  return zipSync(entries)
}

function archiveFile(name: string, bytes: Uint8Array): File {
  return new File([bytes], name, { type: 'application/zip' })
}

function folderFile(path: string, content: string): File {
  const file = new File([content], path.split('/').pop() ?? path, { type: 'text/markdown' })
  Object.defineProperty(file, 'webkitRelativePath', { value: path })
  return file
}

const relativePath = (file: File) => (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name

describe('findTemplateRoot', () => {
  it('uses the archive root when SKILL.md sits there', () => {
    expect(findTemplateRoot(['SKILL.md', 'references/a.md', 'scripts/run.sh'])).toBe('')
  })

  it('uses the single wrapper folder that holds SKILL.md', () => {
    expect(findTemplateRoot(['pkg/SKILL.md', 'pkg/references/a.md'])).toBe('pkg/')
  })

  it('reports no root when two top level directories both hold SKILL.md', () => {
    expect(findTemplateRoot(['a/SKILL.md', 'b/SKILL.md'])).toBeUndefined()
  })

  it('reports no root when SKILL.md sits two levels deep', () => {
    expect(findTemplateRoot(['a/b/SKILL.md'])).toBeUndefined()
  })
})

describe('readTemplateArchive', () => {
  it('keeps arbitrary directories next to a root SKILL.md', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'references/chain-tracing.md': strToU8('# 链路\n'),
      'agents/openai.yaml': strToU8('interface: {}\n'),
      'scripts/run.sh': strToU8('echo hi\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([
      { path: 'SKILL.md', content: '# 审查\n' },
      { path: 'agents/openai.yaml', content: 'interface: {}\n' },
      { path: 'references/chain-tracing.md', content: '# 链路\n' },
      { path: 'scripts/run.sh', content: 'echo hi\n' },
    ])
    expect(result.skipped).toEqual([])
  })

  it('strips the single wrapper folder above the template root', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'go-review/SKILL.md': strToU8('# 审查\n'),
      'go-review/references/checklist.md': strToU8('# 清单\n'),
      'go-review/scripts/run.sh': strToU8('echo hi\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([
      { path: 'SKILL.md', content: '# 审查\n' },
      { path: 'references/checklist.md', content: '# 清单\n' },
      { path: 'scripts/run.sh', content: 'echo hi\n' },
    ])
  })

  it('takes the wrapper root and skips stray entries beside it', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'go-review/SKILL.md': strToU8('# 审查\n'),
      'README.md': strToU8('# 散落文件\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
    expect(result.skipped).toEqual(['README.md'])
  })

  it('skips macOS metadata and junk entries', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'go-review/SKILL.md': strToU8('# 审查\n'),
      'go-review/.DS_Store': strToU8('junk'),
      'go-review/node_modules/x.js': strToU8('junk'),
      'go-review/scripts/tool.pyc': strToU8('junk'),
      'go-review/notes.md~': strToU8('junk'),
      '__MACOSX/go-review/SKILL.md': strToU8('# shadow\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
    expect(result.skipped).toEqual([
      'go-review/.DS_Store',
      'go-review/node_modules/x.js',
      'go-review/scripts/tool.pyc',
      'go-review/notes.md~',
      '__MACOSX/go-review/SKILL.md',
    ])
  })

  it('does not treat a junk directory as the template root', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'node_modules/SKILL.md': strToU8('# 依赖\n'),
    }))

    await expect(readTemplateArchive(file)).rejects.toThrow('SKILL.md')
  })

  it('rejects an archive without SKILL.md at the root or one level down', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'references/a.md': strToU8('# a\n'),
    }))

    await expect(readTemplateArchive(file)).rejects.toThrow('SKILL.md')
  })

  it('rejects an empty archive', async () => {
    const file = archiveFile('empty.zip', archiveBytes({}))

    await expect(readTemplateArchive(file)).rejects.toThrow('SKILL.md')
  })

  it('rejects an archive with two wrapper roots', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'a/SKILL.md': strToU8('# a\n'),
      'b/SKILL.md': strToU8('# b\n'),
    }))

    await expect(readTemplateArchive(file)).rejects.toThrow('SKILL.md')
  })

  it('skips entries that are not valid UTF-8', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'references/binary.png': new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0xff, 0xfe]),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
    expect(result.skipped).toEqual(['references/binary.png'])
  })

  it('sorts imported files by path', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'pkg/references/zeta.md': strToU8('z'),
      'pkg/SKILL.md': strToU8('s'),
      'pkg/references/alpha.md': strToU8('a'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files.map((entry) => entry.path)).toEqual([
      'SKILL.md',
      'references/alpha.md',
      'references/zeta.md',
    ])
  })

  it('accepts an upper case extension', async () => {
    const file = archiveFile('TEMPLATE.ZIP', archiveBytes({ 'SKILL.md': strToU8('# 审查\n') }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([{ path: 'SKILL.md', content: '# 审查\n' }])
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

  it('rejects an entry that expands beyond 1 MiB', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'references/huge.md': new Uint8Array(1024 * 1024 + 1),
    }))

    await expect(readTemplateArchive(file)).rejects.toThrow('1 MiB')
  })

  it('rejects an archive that expands beyond 8 MiB in total', async () => {
    const entries: Record<string, Uint8Array> = { 'SKILL.md': strToU8('# 审查\n') }
    for (let index = 0; index < 8; index += 1) {
      entries[`references/part-${index}.md`] = new Uint8Array(1024 * 1024)
    }
    const bytes = archiveBytes(entries)
    const file = archiveFile('template.zip', bytes)

    await expect(readTemplateArchive(file)).rejects.toThrow('8 MiB')
  })

  it('rejects an archive with too many entries', async () => {
    const entries: Record<string, Uint8Array> = { 'SKILL.md': strToU8('# 审查\n') }
    for (let index = 0; index < 512; index += 1) {
      entries[`references/f${index}.md`] = strToU8('x')
    }
    const bytes = archiveBytes(entries)
    const file = archiveFile('template.zip', bytes)

    await expect(readTemplateArchive(file)).rejects.toThrow('512')
  })

  it('skips junk entries before they consume the decompression budget', async () => {
    const file = archiveFile('template.zip', archiveBytes({
      'SKILL.md': strToU8('# 审查\n'),
      'node_modules/huge.js': new Uint8Array(2 * 1024 * 1024),
      'references/a.md': strToU8('# a\n'),
    }))

    const result = await readTemplateArchive(file)

    expect(result.files).toEqual([
      { path: 'SKILL.md', content: '# 审查\n' },
      { path: 'references/a.md', content: '# a\n' },
    ])
    expect(result.skipped).toEqual(['node_modules/huge.js'])
  })

  it('rejects an archive whose assembled files exceed the file count limit', async () => {
    const entries: Record<string, Uint8Array> = { 'SKILL.md': strToU8('# 审查\n') }
    for (let index = 0; index < 64; index += 1) {
      entries[`references/f${index}.md`] = strToU8('x')
    }
    const file = archiveFile('template.zip', archiveBytes(entries))

    await expect(readTemplateArchive(file)).rejects.toThrow('64')
  })
})

describe('readTemplateFolder', () => {
  it('strips the picked folder and keeps arbitrary directories', async () => {
    const result = await readTemplateFolder([
      folderFile('robustness-review/SKILL.md', '# 入口\n'),
      folderFile('robustness-review/references/chain-tracing.md', '# 链路\n'),
      folderFile('robustness-review/agents/openai.yaml', 'interface: {}\n'),
      folderFile('robustness-review/scripts/run.sh', 'echo hi\n'),
    ], relativePath)

    expect(result.files.map((entry) => entry.path)).toEqual([
      'SKILL.md',
      'agents/openai.yaml',
      'references/chain-tracing.md',
      'scripts/run.sh',
    ])
    expect(result.skipped).toEqual([])
  })

  it('skips junk files and reports their original paths', async () => {
    const result = await readTemplateFolder([
      folderFile('pkg/SKILL.md', '# 入口\n'),
      folderFile('pkg/references/a.md', '# a\n'),
      folderFile('pkg/.hidden.md', 'hidden'),
      folderFile('pkg/node_modules/x.js', 'junk'),
    ], relativePath)

    expect(result.files.map((entry) => entry.path)).toEqual(['SKILL.md', 'references/a.md'])
    expect(result.skipped).toEqual(['pkg/.hidden.md', 'pkg/node_modules/x.js'])
  })

  it('rejects a folder without SKILL.md at the root or one level down', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/references/a.md', '# a\n'),
    ], relativePath)).rejects.toThrow('SKILL.md')
  })

  it('prompts in English when the template is missing SKILL.md', async () => {
    await setLocale('en')
    const skill = new File([new Uint8Array([0xff, 0xfe])], 'SKILL.md', { type: 'text/markdown' })
    Object.defineProperty(skill, 'webkitRelativePath', { value: 'pkg/SKILL.md' })

    await expect(readTemplateFolder([skill], relativePath)).rejects.toThrow('The template is missing SKILL.md.')
  })

  it('rejects a folder with more than 64 files', async () => {
    const files = [folderFile('pkg/SKILL.md', '# 入口\n')]
    for (let index = 0; index < 64; index += 1) {
      files.push(folderFile(`pkg/references/f${index}.md`, 'x'))
    }

    await expect(readTemplateFolder(files, relativePath)).rejects.toThrow('64')
  })

  it('rejects a file above 1 MiB', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/SKILL.md', '# 入口\n'),
      folderFile('pkg/big.md', 'a'.repeat((1 << 20) + 1)),
    ], relativePath)).rejects.toThrow('1 MiB')
  })

  it('rejects a bundle above 4 MiB in total', async () => {
    const files = [folderFile('pkg/SKILL.md', '# 入口\n')]
    for (let index = 0; index < 4; index += 1) {
      files.push(folderFile(`pkg/references/part-${index}.md`, 'a'.repeat(1 << 20)))
    }

    await expect(readTemplateFolder(files, relativePath)).rejects.toThrow('4 MiB')
  })

  it('rejects a bundle above 200000 code points', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/SKILL.md', 'a'.repeat(200_001)),
    ], relativePath)).rejects.toThrow('200000')
  })

  it('rejects a path with more than 8 segments', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/SKILL.md', '# 入口\n'),
      folderFile('pkg/a/b/c/d/e/f/g/h/i.md', 'x'),
    ], relativePath)).rejects.toThrow('8 段')
  })

  it('rejects a segment above 128 characters', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/SKILL.md', '# 入口\n'),
      folderFile(`pkg/references/${'a'.repeat(129)}.md`, 'x'),
    ], relativePath)).rejects.toThrow('128')
  })

  it('rejects an invalid path character', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/SKILL.md', '# 入口\n'),
      folderFile('pkg/references/a?.md', 'x'),
    ], relativePath)).rejects.toThrow('非法字符')
  })

  it('rejects a reserved segment name', async () => {
    await expect(readTemplateFolder([
      folderFile('pkg/SKILL.md', '# 入口\n'),
      folderFile('pkg/references/CON.md', 'x'),
    ], relativePath)).rejects.toThrow('保留名称')
  })
})
