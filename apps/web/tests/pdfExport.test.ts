import { describe, expect, it } from 'vitest'
import { buildPdfBytes, exportPdfBlob, measurePdfText } from '../app/utils/pdfExport'
import { DEFAULT_TYPOGRAPHY, normalizeTypography } from '../app/utils/typography'

function toLatin1(bytes: Uint8Array): string {
  return Buffer.from(bytes).toString('latin1')
}

function hexOf(text: string): string {
  let out = ''
  for (const ch of text) {
    out += ch.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')
  }
  return out
}

/** Decode text shown in all BT/ET blocks (single-byte for Latin fonts, UTF-16BE for STSong). */
function decodePdfText(pdf: string): string {
  let out = ''
  const re = /BT\n\/(F\d+) [\d.]+ Tf[\s\S]*?<([0-9A-F]+)> Tj/g
  let match: RegExpExecArray | null
  while ((match = re.exec(pdf))) {
    const font = match[1]!
    const hex = match[2]!
    if (font === 'F1') {
      for (let i = 0; i < hex.length; i += 4) {
        out += String.fromCharCode(parseInt(hex.slice(i, i + 4), 16))
      }
    } else {
      for (let i = 0; i < hex.length; i += 2) {
        out += String.fromCharCode(parseInt(hex.slice(i, i + 2), 16))
      }
    }
  }
  return out
}

function findTextX(pdf: string, hex: string): number | null {
  const re = new RegExp(`1 0 0 1 ([\\d.]+) [\\d.]+ Tm\\n<${hex}> Tj`)
  const match = re.exec(pdf)
  return match ? Number(match[1]) : null
}

describe('measurePdfText', () => {
  it('measures full-width CJK and proportional ASCII text', () => {
    expect(measurePdfText('中文', 12)).toBe(24)
    expect(measurePdfText('A', 10)).toBeCloseTo(7.22)
    expect(measurePdfText(' ', 10)).toBeCloseTo(2.5)
  })
})

describe('buildPdfBytes', () => {
  it('creates a real text PDF with Songti for Chinese and Times for Latin', () => {
    const { bytes } = buildPdfBytes('\\section{引言}\nHello 世界 123，这是一段可复制的中文正文。', '中文测试')
    const text = toLatin1(bytes)
    expect(text.startsWith('%PDF-1.4\n')).toBe(true)
    expect(text).toContain('/Subtype /Type0')
    expect(text).toContain('/BaseFont /STSong-Light')
    expect(text).toContain('/Encoding /UniGB-UCS2-H')
    expect(text).toContain('/Subtype /CIDFontType0')
    expect(text).toContain('/BaseFont /Times-Roman')
    expect(text).toContain('/BaseFont /Times-Bold')
    expect(text).toContain('/BaseFont /Times-Italic')
    expect(text).toContain('/BaseFont /Times-BoldItalic')
    expect(text).toContain('/BaseFont /Courier')
    expect(text).toContain('/W [1 [')
    expect(text).not.toContain('/Subtype /Image')
    expect(text.endsWith('%%EOF\n')).toBe(true)

    // Latin runs use the Times resource with single-byte hex strings.
    expect(text).toMatch(/\/F2 [\d.]+ Tf[\s\S]*?<48656C6C6F20> Tj/)
    // Chinese runs use STSong with UTF-16BE hex strings.
    expect(hexOf('中文测试')).toBe('4E2D65876D4B8BD5')
    expect(text).toContain(`<${hexOf('，这是一段可复制的中文正文。')}> Tj`)
    const decoded = decodePdfText(text)
    expect(decoded).toContain('中文测试')
    expect(decoded).toContain('Hello 世界 123，这是一段可复制的中文正文。')

    // xref offsets must point at the corresponding "N 0 obj" lines.
    const xrefStart = text.lastIndexOf('\nxref\n') + 1
    const xrefLines = text.slice(xrefStart).split('\n')
    expect(xrefLines[0]).toBe('xref')
    const countMatch = /^0 (\d+)$/.exec(xrefLines[1]!)
    expect(countMatch).not.toBeNull()
    const entries = Number(countMatch![1]) - 1
    for (let id = 1; id <= entries; id++) {
      const entry = xrefLines[2 + id]!
      const offset = Number(entry.slice(0, 10))
      expect(text.slice(offset, offset + `${id} 0 obj`.length)).toBe(`${id} 0 obj`)
    }
  })

  it('starts on a fresh page when content overflows', () => {
    const paragraphs = Array.from({ length: 80 }, (_, index) => `第 ${index + 1} 段用于测试自动分页。`).join('\n\n')
    const { bytes } = buildPdfBytes(paragraphs, '长文档')
    const text = toLatin1(bytes)
    const count = Number(/\/Type \/Pages[\s\S]*?\/Count (\d+)/.exec(text)?.[1] ?? '0')
    expect(count).toBeGreaterThanOrEqual(2)
    const decoded = decodePdfText(text)
    expect(decoded).toContain('第 1 页 / 共')
    expect(decoded).toContain(`第 ${count} 页 / 共 ${count} 页`)
  })

  it('renders lists, quotes, math, tables and code as text operators', () => {
    const src = [
      '\\begin{itemize}',
      '\\item 条目一',
      '\\end{itemize}',
      '\\begin{quote}',
      '引用',
      '\\end{quote}',
      '\\[ E = mc^2 \\]',
      '\\begin{tabular}{ll}',
      'A & B \\\\',
      '1 & 2',
      '\\end{tabular}',
      '\\begin{verbatim}',
      'print("hello")',
      '\\end{verbatim}',
    ].join('\n')
    const { bytes } = buildPdfBytes(src, '综合')
    const text = toLatin1(bytes)
    const decoded = decodePdfText(text)
    for (const snippet of ['条目一', '引用', 'E = mc', 'print("hello")']) {
      expect(decoded).toContain(snippet)
    }
    // Code blocks use the Courier resource for ASCII text.
    expect(text).toMatch(/\/F6 [\d.]+ Tf[\s\S]*?<7072696E74282268656C6C6F2229> Tj/)
  })

  it('falls back for glyphs missing from the GB1 CMap', () => {
    const { bytes } = buildPdfBytes('数值 · 单位（²）', '符号')
    const decoded = decodePdfText(toLatin1(bytes))
    expect(decoded).toContain('数值 * 单位（^2）')
  })
})

describe('typography options', () => {
  it('normalizes invalid or partial values to defaults', () => {
    expect(normalizeTypography(undefined)).toEqual(DEFAULT_TYPOGRAPHY)
    expect(normalizeTypography({ bodySize: 14, lineSpacing: 2, firstLineIndent: false })).toEqual({
      bodySize: 14,
      lineSpacing: 2,
      firstLineIndent: false,
    })
    expect(normalizeTypography({ bodySize: 100, lineSpacing: 0 })).toEqual({
      bodySize: 18,
      lineSpacing: 1.2,
      firstLineIndent: true,
    })
  })

  it('applies body size, line spacing and first-line indent to the PDF layout', () => {
    const source = '\\section{引言}\n正文'
    const defaultPdf = toLatin1(buildPdfBytes(source, '标题').bytes)
    const defaultX = findTextX(defaultPdf, hexOf('正文'))
    // MARGIN_X (64) + two-character indent (2 × 12pt) = 88.
    expect(defaultX).toBe(88)

    const compactPdf = toLatin1(
      buildPdfBytes(source, '标题', { bodySize: 14, lineSpacing: 1.5, firstLineIndent: false }).bytes,
    )
    expect(findTextX(compactPdf, hexOf('正文'))).toBe(64)
    expect(compactPdf).toContain('/F1 14 Tf')
    expect(compactPdf).not.toBe(defaultPdf)
  })
})

describe('exportPdfBlob', () => {
  it('returns an application/pdf Blob', async () => {
    const { blob } = await exportPdfBlob({ title: '标题', source: '正文' })
    expect(blob.type).toBe('application/pdf')
    expect(blob.size).toBeGreaterThan(100)
  })
})
