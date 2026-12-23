// 无依赖的 ZIP 打包（store 方式，不压缩）：用于「导出 Markdown 目录 .zip」。
// 只支持浏览器 File/Blob 与 Node（vitest）都能跑的纯字节实现，避免引入第三方压缩库。
// 文件名使用 UTF-8（通用标志位 bit 11），中文目录/文件名在各平台解压均正常。

/** 一个待写入 ZIP 的文件：路径（用 / 分隔）与内容。 */
export interface ZipEntry {
  path: string
  content: string | Uint8Array
}

/** 把文本按 UTF-8 编码。 */
function utf8(text: string): Uint8Array {
  return new TextEncoder().encode(text)
}

/** CRC32 查表（IEEE 802.3 多项式）。 */
const CRC_TABLE = (() => {
  const table = new Uint32Array(256)
  for (let i = 0; i < 256; i++) {
    let c = i
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    table[i] = c >>> 0
  }
  return table
})()

/** 计算字节的 CRC32。 */
export function crc32(data: Uint8Array): number {
  let c = 0xffffffff
  for (let i = 0; i < data.length; i++) c = CRC_TABLE[(c ^ data[i]) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}

/** 写入小端 16 位。 */
function u16(view: DataView, offset: number, value: number): void {
  view.setUint16(offset, value & 0xffff, true)
}

/** 写入小端 32 位。 */
function u32(view: DataView, offset: number, value: number): void {
  view.setUint32(offset, value >>> 0, true)
}

/** 打包成 ZIP 字节（store 方式；空路径会被忽略）。 */
export function buildZip(entries: ZipEntry[]): Uint8Array {
  const files = entries
    .map((e) => ({ path: e.path.replace(/^\/+/, ''), data: typeof e.content === 'string' ? utf8(e.content) : e.content }))
    .filter((e) => e.path.length > 0)

  const locals: Uint8Array[] = []
  const centrals: Uint8Array[] = []
  let offset = 0

  for (const f of files) {
    const name = utf8(f.path)
    const crc = crc32(f.data)
    const size = f.data.length

    const local = new Uint8Array(30 + name.length + size)
    const lv = new DataView(local.buffer)
    u32(lv, 0, 0x04034b50) // 本地文件头签名
    u16(lv, 4, 20) // 解压所需版本
    u16(lv, 6, 0x0800) // 通用标志：UTF-8 文件名
    u16(lv, 8, 0) // 压缩方式：store
    u16(lv, 10, 0) // 修改时间
    u16(lv, 12, 0) // 修改日期
    u32(lv, 14, crc)
    u32(lv, 18, size) // 压缩后大小 = 原始大小（store）
    u32(lv, 22, size)
    u16(lv, 26, name.length)
    u16(lv, 28, 0) // extra 长度
    local.set(name, 30)
    local.set(f.data, 30 + name.length)

    const central = new Uint8Array(46 + name.length)
    const cv = new DataView(central.buffer)
    u32(cv, 0, 0x02014b50) // 中央目录签名
    u16(cv, 4, 20) // 创建者版本
    u16(cv, 6, 20) // 解压所需版本
    u16(cv, 8, 0x0800) // 标志：UTF-8
    u16(cv, 10, 0) // 压缩方式
    u16(cv, 12, 0)
    u16(cv, 14, 0)
    u32(cv, 16, crc)
    u32(cv, 20, size)
    u32(cv, 24, size)
    u16(cv, 28, name.length)
    u16(cv, 30, 0) // extra
    u16(cv, 32, 0) // comment
    u16(cv, 34, 0) // 起始磁盘号
    u16(cv, 36, 0) // 内部属性
    u32(cv, 38, 0) // 外部属性
    u32(cv, 42, offset) // 本地文件头偏移
    central.set(name, 46)

    locals.push(local)
    centrals.push(central)
    offset += local.length
  }

  const cdSize = centrals.reduce((n, c) => n + c.length, 0)
  const eocd = new Uint8Array(22)
  const ev = new DataView(eocd.buffer)
  u32(ev, 0, 0x06054b50) // 中央目录结束记录
  u16(ev, 4, 0)
  u16(ev, 6, 0)
  u16(ev, 8, files.length)
  u16(ev, 10, files.length)
  u32(ev, 12, cdSize)
  u32(ev, 16, offset)
  u16(ev, 20, 0)

  const out = new Uint8Array(offset + cdSize + eocd.length)
  let p = 0
  for (const part of [...locals, ...centrals, eocd]) {
    out.set(part, p)
    p += part.length
  }
  return out
}
