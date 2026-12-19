export type ReferenceType =
  | 'article'
  | 'book'
  | 'inproceedings'
  | 'incollection'
  | 'thesis'
  | 'report'
  | 'misc'

export interface ReferenceAuthor {
  family: string
  given?: string
  literal?: string
}

export interface Reference {
  id: string
  space_id: string
  key: string
  type: ReferenceType
  title: string
  authors: ReferenceAuthor[]
  editors: ReferenceAuthor[]
  year: string
  container_title: string
  publisher: string
  publisher_place: string
  institution: string
  volume: string
  issue: string
  pages: string
  edition: string
  doi: string
  url: string
  isbn: string
  note: string
  created_by: string
  created_at: string
  updated_at: string
}

export type ReferenceInput = Omit<
  Reference,
  'id' | 'space_id' | 'created_by' | 'created_at' | 'updated_at'
>

export type CitationStyle = 'gb7714' | 'apa' | 'ieee'

export interface ReferenceImportIssue {
  index: number
  key?: string
  message: string
}

export interface ReferenceImportResult {
  created: number
  updated: number
  skipped: number
  errors: ReferenceImportIssue[]
}

export type LiteratureProvider = 'all' | 'crossref' | 'semanticscholar'

/** External metadata returned by GET /references/fetch or /references/lookup. */
export interface FetchedReference extends ReferenceInput {
  abstract?: string
  source: string
  external_id?: string
  in_library?: boolean
}

export interface LiteratureSearchResponse {
  items: FetchedReference[]
  total: number
  provider: string
  query: string
  warnings?: string[]
}

export const REFERENCE_TYPES: Array<{ value: ReferenceType; label: string; badge: string }> = [
  { value: 'article', label: '期刊论文', badge: 'J' },
  { value: 'book', label: '专著', badge: 'M' },
  { value: 'inproceedings', label: '会议论文', badge: 'C' },
  { value: 'incollection', label: '论文集章节', badge: 'C' },
  { value: 'thesis', label: '学位论文', badge: 'D' },
  { value: 'report', label: '报告', badge: 'R' },
  { value: 'misc', label: '其他', badge: 'Z' },
]
