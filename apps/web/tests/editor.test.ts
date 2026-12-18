import { describe, expect, it } from 'vitest'
import {
  buildComposeRequest,
  countWords,
  describeComposeFailure,
  markdownToPlainPreview,
  normalizeDocTitle,
  validateComposeInput,
  validateDocTitle,
} from '../app/utils/editor'

describe('editor helpers', () => {
  it('counts Han characters and Latin words like the server', () => {
    expect(countWords('')).toBe(0)
    expect(countWords('人工智能')).toBe(4)
    expect(countWords('Hello, world!')).toBe(2)
    expect(countWords('人工智能 AI 写作2026')).toBe(8)
    expect(countWords('关于 GPT-4 的讨论')).toBe(7)
  })

  it('strips Markdown for safe plain previews', () => {
    const plain = markdownToPlainPreview('# 标题\n\n这是**加粗**文字，见[链接](https://example.com)。\n\n- 条目')
    expect(plain).toContain('标题')
    expect(plain).toContain('这是加粗文字')
    expect(plain).toContain('链接（https://example.com）')
    expect(plain).toContain('· 条目')
    expect(plain).not.toContain('**')
  })

  it('validates and normalizes titles', () => {
    expect(normalizeDocTitle('   ')).toBe('未命名文档')
    expect(normalizeDocTitle('  两个   空格  ')).toBe('两个 空格')
    expect(validateDocTitle('')).toBe('请输入文档标题')
    expect(validateDocTitle('标题')).toBeNull()
    expect(validateDocTitle('x'.repeat(161))).toContain('160')
  })

  it('builds compose requests with clamped context and KB ids', () => {
    const req = buildComposeRequest({
      action: 'polish',
      instruction: ' 更凝练 ',
      selectedText: ' 这是选中的文字 ',
      contextBefore: '前文',
      contextAfter: '后文',
      documentId: 'doc-1',
      kbIds: ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k'],
      useSearch: true,
    })
    expect(req.action).toBe('polish')
    expect(req.text).toBe('这是选中的文字')
    expect(req.instruction).toBe('更凝练')
    expect(req.context_before).toBe('前文')
    expect(req.context_after).toBe('后文')
    expect(req.document_id).toBe('doc-1')
    expect(req.kb_ids).toHaveLength(10)
    expect(req.use_search).toBe(true)
    expect(req.max_tokens).toBe(1000)
    const long = buildComposeRequest({ action: 'continue', contextBefore: 'x'.repeat(9000), contextAfter: 'y'.repeat(9000) })
    expect(long.context_before?.length).toBe(8000)
    expect(long.context_after?.length).toBe(8000)
  })

  it('omits document context for an empty custom instruction without selection', () => {
    const req = buildComposeRequest({ action: 'custom', contextBefore: '前文', contextAfter: '后文' })
    expect(req.context_before).toBeUndefined()
    expect(req.context_after).toBeUndefined()
  })

  it('validates actions against the current selection', () => {
    expect(validateComposeInput({ action: 'rewrite', selectedText: '' })).toContain('选中')
    expect(validateComposeInput({ action: 'polish', selectedText: '文字' })).toBeNull()
    expect(validateComposeInput({ action: 'custom', instruction: '   ' })).toContain('自定义要求')
    expect(validateComposeInput({ action: 'custom', instruction: '写一段总结' })).toBeNull()
    expect(validateComposeInput({ action: 'continue', instruction: 'x'.repeat(2001) })).toContain('2000')
    expect(validateComposeInput({ action: 'continue' })).toBeNull()
  })

  it('maps common compose failures to actionable hints', () => {
    const quota = describeComposeFailure({ status: 402, code: 'quota_exceeded', message: '额度不足' })
    expect(quota.retryable).toBe(false)
    expect(quota.hint).toContain('用量')
    const rate = describeComposeFailure({ status: 429, code: 'rate_limited' })
    expect(rate.retryable).toBe(true)
    const provider = describeComposeFailure({ status: 502, code: 'provider_unavailable', message: '模型服务暂时不可用' })
    expect(provider.retryable).toBe(true)
  })
})
