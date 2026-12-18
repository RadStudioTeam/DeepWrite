import { describe, expect, it } from 'vitest'
import {
  conversationTitleFromMessage,
  formatScore,
  isPrivateHostname,
  safeHttpUrl,
  scorePercent,
  sourceStatusLabel,
  validateHttpUrl,
  validateKnowledgeBaseName,
  validateNoteContent,
  validateUploadFile,
  validateConversationTitle,
} from '../app/utils/research'

describe('research / knowledge helpers', () => {
  it('validates upload types and sizes before hitting the API', () => {
    const limit = 20 * 1024 * 1024
    expect(validateUploadFile({ name: 'paper.pdf', size: 1024 }, limit)).toBeNull()
    expect(validateUploadFile({ name: 'notes.MD', size: 10 }, limit)).toBeNull()
    expect(validateUploadFile({ name: 'malware.exe', size: 10 }, limit)).toContain('不支持')
    expect(validateUploadFile({ name: 'empty.txt', size: 0 }, limit)).toContain('空')
    expect(validateUploadFile({ name: 'huge.pdf', size: limit + 1 }, limit)).toContain('超过上限')
    expect(validateUploadFile(null, limit)).toContain('请选择')
  })

  it('rejects non-http and private-host URLs', () => {
    expect(validateHttpUrl('https://example.com/article')).toBeNull()
    for (const url of [
      '',
      'not a url',
      'ftp://example.com/file',
      'http://127.0.0.1:8080/healthz',
      'http://localhost/admin',
      'http://10.0.0.8/',
      'http://172.16.5.4/',
      'http://192.168.1.10/',
      'http://169.254.169.254/latest/meta-data/',
      'http://[::1]/',
      'http://[fe80::1]/',
      'http://100.64.0.1/',
      'javascript:alert(1)',
    ]) {
      expect(validateHttpUrl(url), `expected reject: ${url}`).not.toBeNull()
    }
    expect(isPrivateHostname('example.com')).toBe(false)
    expect(isPrivateHostname('150.0.0.1')).toBe(false)
    expect(isPrivateHostname('localhost')).toBe(true)
  })

  it('only yields http(s) links for citations', () => {
    expect(safeHttpUrl('https://example.com/a?b=1')).toBe('https://example.com/a?b=1')
    expect(safeHttpUrl('javascript:alert(1)')).toBeNull()
    expect(safeHttpUrl('data:text/html,hi')).toBeNull()
    expect(safeHttpUrl('')).toBeNull()
  })

  it('scores, labels and titles behave predictably', () => {
    expect(formatScore(0.3505)).toBe('0.35')
    expect(formatScore('n/a')).toBe('—')
    expect(scorePercent(0.356)).toBe(36)
    expect(scorePercent(2)).toBe(100)
    expect(sourceStatusLabel('ready')).toBe('已就绪')
    expect(sourceStatusLabel('failed')).toBe('解析失败')
    expect(conversationTitleFromMessage('  帮我 梳理   核心争论 ')).toBe('帮我 梳理 核心争论')
    expect(conversationTitleFromMessage('')).toBe('新对话')
    expect(conversationTitleFromMessage('长'.repeat(41))).toBe('长'.repeat(40) + '…')
  })

  it('validates form fields', () => {
    expect(validateKnowledgeBaseName('')).toContain('请填写')
    expect(validateKnowledgeBaseName('x'.repeat(81))).toContain('80')
    expect(validateKnowledgeBaseName('地方志研究')).toBeNull()
    expect(validateKnowledgeBaseName('')).not.toBeNull()
    expect(validateConversationTitle('标题')).toBeNull()
    expect(validateNoteContent('   ')).toContain('请填写')
    expect(validateNoteContent('有效内容')).toBeNull()
  })
})
