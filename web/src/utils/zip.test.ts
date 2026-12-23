// ZIP 打包与 Markdown 目录包：结构回归（标准 zip 可被任意解压器读取）。
import { describe, expect, it } from 'vitest'

import type { DocItem, Group } from '@/types/entities'
import { buildZip, crc32 } from '@/utils/zip'
import { projectMarkdownZipEntries, zipSegment } from '@/utils/export-markdown-zip'

/** 从 zip 字节里读出全部条目名（解析中央目录，验证结构自洽）。 */
function zipNames(bytes: Uint8Array): string[] {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  // 从末尾向前找 EOCD（0x06054b50）
  let eocd = -1
  for (let i = bytes.length - 22; i >= 0; i--) {
    if (view.getUint32(i, true) === 0x06054b50) {
      eocd = i
      break
    }
  }
  if (eocd < 0) throw new Error('no EOCD')
  const count = view.getUint16(eocd + 10, true)
  let offset = view.getUint32(eocd + 16, true)
  const decoder = new TextDecoder()
  const names: string[] = []
  for (let i = 0; i < count; i++) {
    if (view.getUint32(offset, true) !== 0x02014b50) throw new Error('bad central header')
    const nameLen = view.getUint16(offset + 28, true)
    const extraLen = view.getUint16(offset + 30, true)
    const commentLen = view.getUint16(offset + 32, true)
    names.push(decoder.decode(bytes.subarray(offset + 46, offset + 46 + nameLen)))
    offset += 46 + nameLen + extraLen + commentLen
  }
  return names
}

describe('zip', () => {
  it('空列表得到合法空 zip（EOCD 22 字节）', () => {
    const bytes = buildZip([])
    expect(bytes.length).toBe(22)
    expect(zipNames(bytes)).toEqual([])
  })

  it('写入多条文件，中央目录回读条目名一致（UTF-8 中文）', () => {
    const bytes = buildZip([
      { path: '项目/README.md', content: '# 索引' },
      { path: '项目/用户/列表.md', content: '内容' },
    ])
    expect(zipNames(bytes)).toEqual(['项目/README.md', '项目/用户/列表.md'])
  })

  it('空路径被忽略', () => {
    const bytes = buildZip([{ path: '', content: 'x' }, { path: 'a.md', content: 'x' }])
    expect(zipNames(bytes)).toEqual(['a.md'])
  })

  it('CRC32 与标准向量一致', () => {
    expect(crc32(new TextEncoder().encode('123456789'))).toBe(0xcbf43926)
  })
})

describe('projectMarkdownZipEntries', () => {
  const groups = [
    { id: 1, title: '用户', p_id: 0 } as Group,
    { id: 2, title: '详情', p_id: 1 } as Group,
  ]
  const api = {
    id: 10,
    api_name: '列表',
    group_id: 2,
    http_method_type: 'GET',
    url: '/user/list',
    http_request_header: '',
    http_request_params: '',
    http_return_params: '',
    http_return_sample: '',
  }
  const doc = { id: 20, title: '接入说明', group_id: 1, content: '正文' } as DocItem

  it('按分组层级放到对应目录，并生成根 README 索引', () => {
    const { root, entries } = projectMarkdownZipEntries({
      project: { title: '测试项目' },
      groups,
      apis: [api],
      docs: [doc],
    })
    expect(root).toBe('测试项目')
    const paths = entries.map((e) => e.path)
    expect(paths).toContain('测试项目/README.md')
    expect(paths.some((p) => p.startsWith('测试项目/用户/详情/') && p.endsWith('.md'))).toBe(true)
    expect(paths.some((p) => p.startsWith('测试项目/用户/') && p.includes('接入说明'))).toBe(true)
    const readme = entries.find((e) => e.path === '测试项目/README.md')?.content as string
    expect(readme).toContain('GET 列表')
    expect(readme).toContain('接入说明')
  })

  it('重名文档自动加序号，避免互相覆盖', () => {
    const { entries } = projectMarkdownZipEntries({
      project: { title: 'p' },
      groups: [],
      apis: [],
      docs: [
        { id: 1, title: '同名', group_id: 0, content: 'a' } as DocItem,
        { id: 2, title: '同名', group_id: 0, content: 'b' } as DocItem,
      ],
    })
    const names = entries.filter((e) => e.path !== 'p/README.md').map((e) => e.path)
    expect(new Set(names).size).toBe(2)
    expect(names.some((n) => n.endsWith('同名 (2).md'))).toBe(true)
  })

  it('未分组文档落根目录；正文已有标题时不重复加一级标题', () => {
    const { entries } = projectMarkdownZipEntries({
      project: { title: 'p' },
      groups: [],
      apis: [],
      docs: [{ id: 3, title: '示例', group_id: 0, content: '# 已有标题\n正文' } as DocItem],
    })
    const doc = entries.find((e) => e.path !== 'p/README.md')
    expect(doc?.path).toBe('p/示例.md')
    expect(doc?.content as string).toBe('# 已有标题\n正文\n')
  })

  it('zipSegment 清洗非法字符并兜底', () => {
    expect(zipSegment('a/b:c')).toBe('a-b-c')
    expect(zipSegment('   ')).toBe('untitled')
  })
})
