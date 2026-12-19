import type { Component } from 'vue'
import {
  BarChart3,
  BookOpen,
  FileText,
  LayoutDashboard,
  Library,
  MessageSquare,
  Settings,
} from 'lucide-vue-next'

export interface NavItem {
  label: string
  to: string
  icon: Component
  /** Short description used in tooltips / mobile sheet. */
  hint: string
  /** Returns true when the current route belongs to this section. */
  match: (path: string) => boolean
}

export interface NavGroup {
  label: string
  items: NavItem[]
}

export const NAV_GROUPS: NavGroup[] = [
  {
    label: '研究与写作',
    items: [
      {
        label: '工作台',
        to: '/app',
        icon: LayoutDashboard,
        hint: '总览、最近文档与用量',
        match: (path) => path === '/app' || path === '/app/',
      },
      {
        label: '文档',
        to: '/app/docs',
        icon: FileText,
        hint: '写作、版本与 AI 润色',
        match: (path) => path === '/app/docs' || path.startsWith('/app/docs/'),
      },
      {
        label: '文献',
        to: '/app/references',
        icon: Library,
        hint: '参考文献库、引用样式与导入导出',
        match: (path) => path === '/app/references' || path.startsWith('/app/references/'),
      },
      {
        label: '知识库',
        to: '/app/knowledge',
        icon: BookOpen,
        hint: '文献、笔记与语义检索',
        match: (path) => path === '/app/knowledge' || path.startsWith('/app/knowledge/'),
      },
      {
        label: '研究助手',
        to: '/app/research',
        icon: MessageSquare,
        hint: '基于知识库的研究问答',
        match: (path) => path === '/app/research' || path.startsWith('/app/research/'),
      },
    ],
  },
  {
    label: '账户',
    items: [
      {
        label: '用量',
        to: '/app/usage',
        icon: BarChart3,
        hint: 'Token 配额、运行记录与成本',
        match: (path) => path === '/app/usage' || path.startsWith('/app/usage/'),
      },
      {
        label: '设置',
        to: '/app/settings',
        icon: Settings,
        hint: '个人资料、团队空间与审计',
        match: (path) => path === '/app/settings' || path.startsWith('/app/settings/'),
      },
    ],
  },
]

/** All top-level app sections, longest prefix wins. */
const SECTION_TITLES: Array<{ prefix: string; title: string; caption: string }> = [
  { prefix: '/app/settings', title: '设置', caption: '账户、空间与团队' },
  { prefix: '/app/usage', title: '用量与计费', caption: '配额、运行与成本' },
  { prefix: '/app/research', title: '研究助手', caption: '与知识库对话' },
  { prefix: '/app/knowledge', title: '知识库', caption: '让文献成为可检索的知识' },
  { prefix: '/app/references', title: '文献库', caption: '参考文献与引用样式' },
  { prefix: '/app/latex', title: 'LaTeX 语法与教程', caption: '指令、示例与速查' },
  { prefix: '/app/docs', title: '文档', caption: '写作与版本' },
  { prefix: '/app', title: '工作台', caption: '今天的研究与写作' },
]

export interface SectionInfo {
  title: string
  caption: string
}

export function sectionForPath(path: string): SectionInfo {
  const normalized = path.length > 1 ? path.replace(/\/+$/, '') : path
  // /app must only match its exact prefix; other sections match path or path/...
  for (const section of SECTION_TITLES) {
    if (section.prefix === '/app') continue
    if (normalized === section.prefix || normalized.startsWith(`${section.prefix}/`)) {
      return { title: section.title, caption: section.caption }
    }
  }
  return { title: '工作台', caption: '今天的研究与写作' }
}

export function isNavActive(item: NavItem, path: string): boolean {
  return item.match(path)
}
