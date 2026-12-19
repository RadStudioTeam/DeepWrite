/**
 * Document typography settings for the academic-paper PDF export.
 * Stored per document in localStorage; defaults follow Chinese research-paper
 * conventions: 宋体 body + Times New Roman for Latin/numbers, 小四 (12pt),
 * 1.75 line spacing (≈ Word 1.5-line spacing) and 2-character first-line indent.
 */

export interface DocumentTypographyOptions {
  /** Body font size in points. */
  bodySize: number
  /** Line height as a multiple of the body font size. */
  lineSpacing: number
  /** Indent the first line of body paragraphs by two full-width characters. */
  firstLineIndent: boolean
}

export const DEFAULT_TYPOGRAPHY: Readonly<DocumentTypographyOptions> = {
  bodySize: 12,
  lineSpacing: 1.75,
  firstLineIndent: true,
}

export const BODY_SIZE_OPTIONS: ReadonlyArray<{ value: number; label: string; hint: string }> = [
  { value: 10.5, label: '五号', hint: '10.5pt' },
  { value: 12, label: '小四', hint: '12pt' },
  { value: 14, label: '四号', hint: '14pt' },
  { value: 15, label: '小三', hint: '15pt' },
]

export const LINE_SPACING_OPTIONS: ReadonlyArray<{ value: number; label: string }> = [
  { value: 1.5, label: '1.5 倍' },
  { value: 1.75, label: '1.75 倍' },
  { value: 2, label: '2.0 倍' },
]

export function normalizeTypography(input: unknown): DocumentTypographyOptions {
  const record = input && typeof input === 'object' ? (input as Record<string, unknown>) : {}
  const rawSize = record.bodySize
  const rawSpacing = record.lineSpacing
  const bodySize =
    typeof rawSize === 'number' && Number.isFinite(rawSize)
      ? Math.min(18, Math.max(9, rawSize))
      : DEFAULT_TYPOGRAPHY.bodySize
  const lineSpacing =
    typeof rawSpacing === 'number' && Number.isFinite(rawSpacing)
      ? Math.min(2.5, Math.max(1.2, rawSpacing))
      : DEFAULT_TYPOGRAPHY.lineSpacing
  const firstLineIndent =
    typeof record.firstLineIndent === 'boolean'
      ? record.firstLineIndent
      : DEFAULT_TYPOGRAPHY.firstLineIndent
  return { bodySize, lineSpacing, firstLineIndent }
}

export function typographyStorageKey(docId: string): string {
  return `deepwrite-doc-typography:${docId}`
}

export function loadDocumentTypography(docId: string): DocumentTypographyOptions {
  if (typeof window === 'undefined' || !docId) return { ...DEFAULT_TYPOGRAPHY }
  try {
    const raw = window.localStorage.getItem(typographyStorageKey(docId))
    if (!raw) return { ...DEFAULT_TYPOGRAPHY }
    return normalizeTypography(JSON.parse(raw) as unknown)
  } catch {
    return { ...DEFAULT_TYPOGRAPHY }
  }
}

export function saveDocumentTypography(docId: string, value: DocumentTypographyOptions): void {
  if (typeof window === 'undefined' || !docId) return
  try {
    window.localStorage.setItem(typographyStorageKey(docId), JSON.stringify(normalizeTypography(value)))
  } catch {
    /* storage may be unavailable (private mode / quota) */
  }
}
