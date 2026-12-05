// Excel preview: the two things javascript-excel 2.6.0 does not put in its
// workbook model, read straight from the .xlsx package (#2054 spec part X).
//
//   1. Conditional-formatting rules and the differential styles (dxf) they
//      point at — input to our piece 2 (xlsxColourRules.ts).
//   2. Where the charts are: which sheet, how many, anchored at which cell —
//      input to the per-sheet chart notice (X-10). The reader reports drawings
//      only as one "drawings (charts, images, shapes)" warning without a
//      sheet, which cannot tell a chart from a picture.
//
// This runs only after javascript-excel's own `read` accepted the same bytes
// under its limits, so the package is a well-formed zip of bounded size. We
// still bound every part we inflate (MAX_PART_BYTES) and refuse any part with
// a DOCTYPE, because the browser's XML parser is not the reader's.
//
// Nothing here fetches, and nothing from the file becomes markup: the result
// is plain data (strings, numbers, colour objects).

import type { Color } from 'javascript-excel'

/** Largest inflated part we read. A sheet's XML is read only to cut out its
 *  conditional formatting, and the reader already accepted it, so this is a
 *  safety stop, not a format rule. */
export const MAX_PART_BYTES = 256 * 1024 * 1024

export type CfvoType = 'min' | 'max' | 'num' | 'percent' | 'percentile' | 'formula'

export interface ColourScaleRule {
  type: 'colorScale'
  priority: number
  sqref: string
  stops: Array<{ type: CfvoType; val?: string }>
  colors: Color[]
}

export interface CellIsRule {
  type: 'cellIs'
  priority: number
  sqref: string
  operator: string
  formulas: string[]
  stopIfTrue: boolean
  dxfId?: number
}

/** A rule kind piece 2 does not draw (dataBar, iconSet, top10, expression…). */
export interface OtherRule {
  type: string
  priority: number
  sqref: string
}

export type ConditionalRule = ColourScaleRule | CellIsRule | OtherRule

/** The parts of a differential style (dxf) piece 2 can draw. */
export interface DifferentialStyle {
  fill?: Color
  fontColor?: Color
}

export interface ChartPlacement {
  /** The sheet's name as the workbook lists it. */
  sheet: string
  /** 'worksheet': charts placed on a grid; 'chartsheet': a sheet that is only a chart. */
  kind: 'worksheet' | 'chartsheet'
  count: number
  /** Top-left cells of the charts, e.g. 'D2'; absolute-positioned charts have none. */
  anchors: string[]
}

export interface PackageParts {
  /** Conditional-formatting rules per worksheet name (a Map: names come from the file). */
  rules: Map<string, ConditionalRule[]>
  dxfs: DifferentialStyle[]
  charts: ChartPlacement[]
  /** True when a worksheet's drawings hold anything besides charts
   *  (pictures, shapes, text boxes): the preview draws none of them. */
  otherDrawings: boolean
}

export class PackagePartsError extends Error {}

// ── zip ─────────────────────────────────────────────────────────────────

interface ZipEntry {
  name: string
  method: number
  flags: number
  compressedSize: number
  size: number
  localOffset: number
}

function readZipDirectory(bytes: Uint8Array): Map<string, ZipEntry> {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const minEocd = Math.max(0, bytes.length - 22 - 0xffff)
  let eocd = -1
  for (let i = bytes.length - 22; i >= minEocd; i--) {
    if (view.getUint32(i, true) === 0x06054b50) {
      eocd = i
      break
    }
  }
  if (eocd < 0) throw new PackagePartsError('no zip directory')
  const count = view.getUint16(eocd + 10, true)
  let p = view.getUint32(eocd + 16, true)
  if (count === 0xffff || p === 0xffffffff) throw new PackagePartsError('zip64 package')
  const entries = new Map<string, ZipEntry>()
  const decoder = new TextDecoder()
  for (let i = 0; i < count; i++) {
    if (p + 46 > bytes.length || view.getUint32(p, true) !== 0x02014b50) throw new PackagePartsError('bad zip directory')
    const nameLength = view.getUint16(p + 28, true)
    const extraLength = view.getUint16(p + 30, true)
    const commentLength = view.getUint16(p + 32, true)
    const entry: ZipEntry = {
      flags: view.getUint16(p + 8, true),
      method: view.getUint16(p + 10, true),
      compressedSize: view.getUint32(p + 20, true),
      size: view.getUint32(p + 24, true),
      localOffset: view.getUint32(p + 42, true),
      name: decoder.decode(bytes.subarray(p + 46, p + 46 + nameLength)),
    }
    entries.set(entry.name.toLowerCase(), entry)
    p += 46 + nameLength + extraLength + commentLength
  }
  return entries
}

async function inflateEntry(bytes: Uint8Array, entry: ZipEntry): Promise<Uint8Array> {
  if (entry.flags & 1) throw new PackagePartsError('encrypted zip entry')
  if (entry.size > MAX_PART_BYTES) throw new PackagePartsError('part too large')
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const h = entry.localOffset
  if (h + 30 > bytes.length || view.getUint32(h, true) !== 0x04034b50) throw new PackagePartsError('bad zip entry')
  const start = h + 30 + view.getUint16(h + 26, true) + view.getUint16(h + 28, true)
  const data = bytes.subarray(start, start + entry.compressedSize)
  if (entry.method === 0) return data
  if (entry.method !== 8) throw new PackagePartsError('unsupported zip method')
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(data)
      controller.close()
    },
  }).pipeThrough(new DecompressionStream('deflate-raw') as unknown as ReadableWritablePair<Uint8Array, Uint8Array>)
  const reader = stream.getReader()
  const chunks: Uint8Array[] = []
  let total = 0
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    total += value.length
    if (total > MAX_PART_BYTES) {
      await reader.cancel()
      throw new PackagePartsError('part too large')
    }
    chunks.push(value)
  }
  const out = new Uint8Array(total)
  let o = 0
  for (const c of chunks) {
    out.set(c, o)
    o += c.length
  }
  return out
}

class Package {
  private readonly entries: Map<string, ZipEntry>
  constructor(private readonly bytes: Uint8Array) {
    this.entries = readZipDirectory(bytes)
  }
  async text(part: string): Promise<string | null> {
    const entry = this.entries.get(part.toLowerCase())
    if (!entry) return null
    const text = new TextDecoder().decode(await inflateEntry(this.bytes, entry))
    if (/<!DOCTYPE/i.test(text)) throw new PackagePartsError('DOCTYPE in package part')
    return text
  }
  async xml(part: string): Promise<Document | null> {
    const text = await this.text(part)
    return text === null ? null : parseXml(text)
  }
}

// ── xml helpers ─────────────────────────────────────────────────────────

function parseXml(text: string): Document {
  const doc = new DOMParser().parseFromString(text, 'application/xml')
  if (doc.getElementsByTagName('parsererror').length > 0) throw new PackagePartsError('malformed XML part')
  return doc
}

const REL_NS = [
  'http://schemas.openxmlformats.org/officeDocument/2006/relationships',
  'http://purl.oclc.org/ooxml/officeDocument/relationships',
]

function byLocalName(root: Document | Element, name: string): Element[] {
  return Array.from(root.getElementsByTagNameNS('*', name))
}

function childrenByLocalName(el: Element, name: string): Element[] {
  return Array.from(el.children).filter((c) => c.localName === name)
}

function relId(el: Element): string | null {
  for (const ns of REL_NS) {
    const v = el.getAttributeNS(ns, 'id')
    if (v) return v
  }
  return null
}

interface Relationship {
  type: string
  target: string
}

function relsPartOf(part: string): string {
  const slash = part.lastIndexOf('/')
  return `${part.slice(0, slash + 1)}_rels/${part.slice(slash + 1)}.rels`
}

function resolveTarget(fromPart: string, target: string): string {
  if (target.startsWith('/')) return target.slice(1)
  const base = fromPart.slice(0, fromPart.lastIndexOf('/') + 1).split('/').filter(Boolean)
  for (const seg of target.split('/')) {
    if (seg === '..') base.pop()
    else if (seg !== '.' && seg !== '') base.push(seg)
  }
  return base.join('/')
}

async function relationships(pkg: Package, part: string): Promise<Map<string, Relationship>> {
  const out = new Map<string, Relationship>()
  const doc = await pkg.xml(relsPartOf(part))
  if (!doc) return out
  for (const rel of byLocalName(doc, 'Relationship')) {
    const id = rel.getAttribute('Id')
    const type = rel.getAttribute('Type') ?? ''
    const target = rel.getAttribute('Target')
    if (!id || !target || rel.getAttribute('TargetMode') === 'External') continue
    out.set(id, { type: type.slice(type.lastIndexOf('/') + 1).toLowerCase(), target: resolveTarget(part, target) })
  }
  return out
}

function colorOf(el: Element | undefined): Color | undefined {
  if (!el) return undefined
  const rgb = el.getAttribute('rgb')
  if (rgb) return { rgb }
  const theme = el.getAttribute('theme')
  if (theme !== null) {
    const tint = el.getAttribute('tint')
    return tint === null ? { theme: Number(theme) } : { theme: Number(theme), tint: Number(tint) }
  }
  const indexed = el.getAttribute('indexed')
  if (indexed !== null) return { indexed: Number(indexed) }
  if (el.getAttribute('auto') === '1' || el.getAttribute('auto') === 'true') return { auto: true }
  return undefined
}

function cellRef(col: number, row: number): string {
  let n = col + 1
  let letters = ''
  while (n > 0) {
    const m = (n - 1) % 26
    letters = String.fromCharCode(65 + m) + letters
    n = Math.floor((n - 1) / 26)
  }
  return `${letters}${row + 1}`
}

// ── parts ───────────────────────────────────────────────────────────────

const CFVO_TYPES = new Set<CfvoType>(['min', 'max', 'num', 'percent', 'percentile', 'formula'])

/** Cuts <sheetData> out of a sheet's XML so only the small rest is parsed. */
function withoutSheetData(xml: string): string {
  const open = /<([A-Za-z_][\w.-]*:)?sheetData[\s>/]/.exec(xml)
  if (!open) return xml
  const prefix = open[1] ?? ''
  const selfClose = xml.indexOf('/>', open.index)
  const firstGt = xml.indexOf('>', open.index)
  if (selfClose !== -1 && selfClose + 1 === firstGt) return xml.slice(0, open.index) + xml.slice(firstGt + 1)
  const close = `</${prefix}sheetData>`
  const end = xml.indexOf(close, open.index)
  if (end === -1) throw new PackagePartsError('sheetData not closed')
  return xml.slice(0, open.index) + xml.slice(end + close.length)
}

function parseRules(sheetXml: string): ConditionalRule[] {
  if (!/conditionalFormatting/.test(sheetXml)) return []
  const doc = parseXml(withoutSheetData(sheetXml))
  const mainNs = doc.documentElement.namespaceURI
  const rules: ConditionalRule[] = []
  for (const cf of byLocalName(doc, 'conditionalFormatting')) {
    // x14 extension blocks (Excel 2010 data bars and the like) use another
    // namespace and another shape. They are not drawn, but they are listed,
    // so the "not shown" notice names them (X-9).
    if (cf.namespaceURI !== mainNs) {
      const extSqref = byLocalName(cf, 'sqref')[0]?.textContent ?? ''
      for (const rule of childrenByLocalName(cf, 'cfRule')) {
        const priority = Number(rule.getAttribute('priority') ?? Number.MAX_SAFE_INTEGER)
        rules.push({ type: `${rule.getAttribute('type') ?? 'unknown'} (extension)`, priority, sqref: extSqref })
      }
      continue
    }
    const sqref = cf.getAttribute('sqref') ?? ''
    for (const rule of childrenByLocalName(cf, 'cfRule')) {
      const type = rule.getAttribute('type') ?? ''
      const priority = Number(rule.getAttribute('priority') ?? Number.MAX_SAFE_INTEGER)
      if (type === 'colorScale') {
        const scale = childrenByLocalName(rule, 'colorScale')[0]
        if (!scale) continue
        const stops = childrenByLocalName(scale, 'cfvo').map((v) => {
          const t = v.getAttribute('type') as CfvoType
          const val = v.getAttribute('val')
          return val === null ? { type: t } : { type: t, val }
        })
        const colors = childrenByLocalName(scale, 'color').map(colorOf)
        if (
          stops.length >= 2 &&
          stops.length === colors.length &&
          stops.every((s) => CFVO_TYPES.has(s.type)) &&
          colors.every((c): c is Color => c !== undefined)
        ) {
          rules.push({ type, priority, sqref, stops, colors: colors as Color[] })
        } else {
          rules.push({ type: 'colorScale (unreadable)', priority, sqref })
        }
      } else if (type === 'cellIs') {
        const dxf = rule.getAttribute('dxfId')
        const r: CellIsRule = {
          type,
          priority,
          sqref,
          operator: rule.getAttribute('operator') ?? '',
          formulas: childrenByLocalName(rule, 'formula').map((f) => f.textContent ?? ''),
          stopIfTrue: rule.getAttribute('stopIfTrue') === '1' || rule.getAttribute('stopIfTrue') === 'true',
        }
        if (dxf !== null) r.dxfId = Number(dxf)
        rules.push(r)
      } else {
        rules.push({ type, priority, sqref })
      }
    }
  }
  return rules
}

function parseDxfs(stylesXml: Document | null): DifferentialStyle[] {
  if (!stylesXml) return []
  const dxfs = byLocalName(stylesXml, 'dxfs')[0]
  if (!dxfs) return []
  return childrenByLocalName(dxfs, 'dxf').map((dxf) => {
    const out: DifferentialStyle = {}
    const font = childrenByLocalName(dxf, 'font')[0]
    const fontColor = font ? colorOf(childrenByLocalName(font, 'color')[0]) : undefined
    if (fontColor) out.fontColor = fontColor
    const pattern = childrenByLocalName(dxf, 'fill').flatMap((f) => childrenByLocalName(f, 'patternFill'))[0]
    if (pattern && pattern.getAttribute('patternType') !== 'none') {
      // In a dxf, Excel keeps a solid fill's colour in bgColor; some writers
      // put it (also) in fgColor.
      const fill = colorOf(childrenByLocalName(pattern, 'bgColor')[0]) ?? colorOf(childrenByLocalName(pattern, 'fgColor')[0])
      if (fill) out.fill = fill
    }
    return out
  })
}

async function chartsOnWorksheet(pkg: Package, sheetPart: string): Promise<{ count: number; anchors: string[]; other: boolean }> {
  let count = 0
  let other = false
  const anchors: string[] = []
  const rels = await relationships(pkg, sheetPart)
  for (const rel of rels.values()) {
    if (rel.type !== 'drawing') continue
    const drawingRels = await relationships(pkg, rel.target)
    const chartIds = new Set([...drawingRels].filter(([, r]) => r.type === 'chart' || r.type === 'chartex').map(([id]) => id))
    const drawing = await pkg.xml(rel.target)
    if (!drawing) continue
    for (const anchor of Array.from(drawing.documentElement.children)) {
      const charts = byLocalName(anchor, 'chart').filter((el) => {
        const id = relId(el)
        return id !== null && chartIds.has(id)
      })
      if (charts.length === 0) {
        // A picture, shape or text box: not a chart, and not drawn either.
        other = true
        continue
      }
      count += charts.length
      const from = childrenByLocalName(anchor, 'from')[0]
      if (from) {
        const col = Number(childrenByLocalName(from, 'col')[0]?.textContent)
        const row = Number(childrenByLocalName(from, 'row')[0]?.textContent)
        if (Number.isInteger(col) && Number.isInteger(row) && col >= 0 && row >= 0) anchors.push(cellRef(col, row))
      }
    }
  }
  return { count, anchors, other }
}

/**
 * Reads the conditional-formatting rules, the dxf styles and the chart
 * placements of an .xlsx package. Throws PackagePartsError when the package
 * cannot be read this way; the caller shows that, it does not hide it.
 */
export async function readPackageParts(bytes: Uint8Array | ArrayBuffer): Promise<PackageParts> {
  const pkg = new Package(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes))
  const rootRels = await relationships(pkg, '')
  const workbookPart = [...rootRels.values()].find((r) => r.type === 'officedocument')?.target
  if (!workbookPart) throw new PackagePartsError('no workbook part')
  const workbook = await pkg.xml(workbookPart)
  if (!workbook) throw new PackagePartsError('no workbook part')
  const wbRels = await relationships(pkg, workbookPart)

  const rules = new Map<string, ConditionalRule[]>()
  const charts: ChartPlacement[] = []
  let otherDrawings = false
  for (const sheet of byLocalName(workbook, 'sheet')) {
    const name = sheet.getAttribute('name')
    const id = relId(sheet)
    const rel = id === null ? undefined : wbRels.get(id)
    if (name === null || !rel) continue
    if (rel.type === 'chartsheet') {
      charts.push({ sheet: name, kind: 'chartsheet', count: 1, anchors: [] })
      continue
    }
    if (rel.type !== 'worksheet') continue
    const xml = await pkg.text(rel.target)
    if (xml === null) continue
    const sheetRules = parseRules(xml)
    if (sheetRules.length > 0) rules.set(name, sheetRules)
    const found = await chartsOnWorksheet(pkg, rel.target)
    if (found.other) otherDrawings = true
    if (found.count > 0) charts.push({ sheet: name, kind: 'worksheet', count: found.count, anchors: found.anchors })
  }

  const stylesPart = [...wbRels.values()].find((r) => r.type === 'styles')?.target
  const dxfs = parseDxfs(stylesPart ? await pkg.xml(stylesPart) : null)
  return { rules, dxfs, charts, otherDrawings }
}
