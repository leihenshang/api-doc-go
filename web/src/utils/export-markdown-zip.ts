// Markdown 目录包（.zip）构建：把项目按分组层级拆成「一个接口/文档一个 .md + 根目录 README 索引」。
// 纯函数（不碰 DOM / store），便于单测；打包字节由 utils/zip.ts 生成。
import { apiToMarkdown, safeName, type ApiExportInput, type ProjectExportInput } from '@/utils/export-doc'
import type { DocItem, Group } from '@/types/entities'
import type { ZipEntry } from '@/utils/zip'

/** 根目录 README 索引里的一条已落盘文件。 */
export interface MarkdownZipFile {
  /** 相对根目录的路径（正斜杠分隔）。 */
  path: string
  /** README 里展示的链接文字。 */
  title: string
}

/** 构建入参：项目信息 + 分组 + 已选接口/文档。 */
export interface MarkdownZipInput {
  project: ProjectExportInput
  groups: Group[]
  apis: ApiExportInput[]
  docs: DocItem[]
}

/** 去掉路径分隔符等非法字符（每段单独清洗，空段兜底为 `_`）。 */
export function zipSegment(text: string, fallback = 'untitled'): string {
  const cleaned = safeName(text, '').replace(/^\.+|\.+$/g, '')
  return cleaned || fallback
}

/** 分组层级路径（从顶层到该分组，逐段清洗；找不到该分组时返回空数组）。 */
function groupChain(groups: Group[], groupId: number): string[] {
  const byId = new Map(groups.map((g) => [g.id, g]))
  const parts: string[] = []
  let cur = byId.get(groupId)
  let guard = 0
  while (cur && guard++ < 20) {
    parts.unshift(zipSegment(cur.title, '未命名分组'))
    cur = cur.p_id ? byId.get(cur.p_id) : undefined
  }
  return parts
}

/** 同一目录下的重名文件追加 ` (2)`、`(3)` 直到唯一；返回带 `.md` 的文件名。 */
function uniqueMdName(taken: Map<string, Set<string>>, dir: string, base: string): string {
  const seen = taken.get(dir) ?? new Set<string>()
  taken.set(dir, seen)
  let name = `${base}.md`
  for (let i = 2; seen.has(name); i++) name = `${base} (${i}).md`
  seen.add(name)
  return name
}

/** 文档正文：空文档给占位；有正文时在开头补一级标题。 */
function docMarkdown(doc: DocItem): string {
  const body = (doc.content || '').trim()
  const head = `# ${doc.title || '未命名文档'}`
  if (!body) return `${head}\n\n_（空文档）_\n`
  return body.startsWith('#') ? `${body}\n` : `${head}\n\n${body}\n`
}

/** 根目录 README：按目录分节列出全部文件链接。 */
function indexMarkdown(rootTitle: string, files: MarkdownZipFile[]): string {
  const lines: string[] = [`# ${rootTitle}`, '', `共 ${files.length} 个文件。`, '']
  const sorted = [...files].sort((a, b) => a.path.localeCompare(b.path))
  let lastDir = ''
  for (const f of sorted) {
    const idx = f.path.lastIndexOf('/')
    const dir = idx >= 0 ? f.path.slice(0, idx) : ''
    if (dir !== lastDir) {
      lines.push(`## ${dir || '根目录'}`, '')
      lastDir = dir
    }
    lines.push(`- [${f.title.replace(/\|/g, '\\|')}](${f.path.split('/').map(encodeURIComponent).join('/')})`)
  }
  return lines.join('\n') + '\n'
}

/** 构建 zip 条目：根目录 = 项目名，目录树 = 分组层级，文件 = 单个接口/文档的 Markdown。 */
export function projectMarkdownZipEntries(input: MarkdownZipInput): { root: string; entries: ZipEntry[] } {
  const root = zipSegment(input.project.title, 'project')
  const files: ZipEntry[] = []
  const index: MarkdownZipFile[] = []
  const taken = new Map<string, Set<string>>()

  const push = (dir: string, title: string, body: string): void => {
    const base = zipSegment(title)
    const name = uniqueMdName(taken, dir, base)
    const path = [root, dir, name].filter(Boolean).join('/')
    files.push({ path, content: body })
    index.push({ path: path.slice(root.length + 1), title })
  }

  for (const api of input.apis) {
    const dir = groupChain(input.groups, api.group_id).join('/')
    const label = `${api.http_method_type || 'GET'} ${api.api_name || '未命名接口'}`
    push(dir, label, apiToMarkdown(api, input.groups, 1))
  }
  for (const doc of input.docs) {
    const dir = groupChain(input.groups, doc.group_id).join('/')
    push(dir, doc.title || '未命名文档', docMarkdown(doc))
  }

  const readme: ZipEntry = { path: `${root}/README.md`, content: indexMarkdown(input.project.title || root, index) }
  return { root, entries: [readme, ...files] }
}
