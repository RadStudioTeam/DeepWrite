# DESIGN.md — DeepWrite 设计系统

本文件是 DeepWrite 前端视觉与交互设计的唯一权威描述。所有 token、组件类名、布局规则的真源在 [apps/web/app/assets/css/main.css](../apps/web/app/assets/css/main.css)；本文件解释 *为什么这样定*、*如何使用*、*边界在哪里*。若本文件与代码冲突，以代码为准并回写本文件。

## 1. 设计语言：学术编辑部（Academic Editorial）

DeepWrite 的界面像一张温热的稿纸，而不是一块冷光屏。

- **暖纸（Paper）**：整体底色是偏暖的米色，模拟旧纸张与稿纸的质感；正文文字是墨色而非纯黑。
- **朱砂（Cinnabar）**：唯一的行动色，像书画落款的印章，只用于主按钮、焦点描边、当前导航指示、关键链接。全界面红色出现的面积必须克制——超过 10% 就是失控。
- **深林（Forest）**：侧边栏与登录页的深色面板，墨绿近黑，与暖纸形成昼夜对比；暗面上的点缀色是哑光金（Gold）而非白。
- **纸纹（Grain）**：深色面板叠加一层细微噪点纹理（`--grain`，SVG fractal noise，multiply / soft-light 混合），避免纯色块的塑料感。
- **衬体标题 + 黑体正文**：大标题与品牌用字用 Noto Serif SC，UI 与正文用 Noto Sans SC；等宽字体只用于数字与代码。

气质参照：安静、精确、学术编辑；不做花哨渐变按钮、不堆阴影、不用亮蓝亮紫。

## 2. 颜色 Token

### 2.1 纸与墨（亮色面）

| Token | 值 | 用途 |
|---|---|---|
| `--paper` | `#f4f0e8` | 页面底色 |
| `--paper-2` | `#eee8dc` | 次级纸面 / 禁用态背景 |
| `--paper-3` / `--paper-deep` | `#e6dfd1` / `#e9e3d6` | 更深一层纸面 |
| `--surface` | `#fbf9f4` | 卡片背景 |
| `--surface-raised` | `#fffdf9` | 输入框、浮起表面 |
| `--surface-sunk` | `#f6f2ea` | 内凹表面（chip、alert） |
| `--ink` | `#22201b` | 正文 |
| `--ink-2` | `#49453c` | 次要正文 |
| `--ink-3` | `#6f695c` | 辅助说明 |
| `--ink-4` | `#958e7f` | 占位符、最弱文字 |
| `--ink-5` | `#b3ac9d` | 禁用、分隔弱文字 |

### 2.2 深林（暗色面）

| Token | 值 | 用途 |
|---|---|---|
| `--forest` | `#1f2a24` | 侧边栏主背景（实际叠两层径向金/朱红晕染） |
| `--forest-deep` | `#17211c` | 渐变末端 / 深色按钮 hover |
| `--forest-soft` | `#26362e` | 登录编辑面板起始色 |
| `--forest-line` | `rgba(244,240,232,0.11)` | 暗面发丝分隔线 |
| `--on-forest` | `#ece7db` | 暗面主文字 |
| `--on-forest-soft` | `#b8c0b5` | 暗面次要文字 |
| `--on-forest-faint` | `#8b978d` | 暗面最弱文字 |

### 2.3 强调色

| Token | 值 | 用途 |
|---|---|---|
| `--cinnabar` | `#b94a2f` | **行动色**：主按钮、焦点、当前态 |
| `--cinnabar-deep` | `#a03d25` | 主按钮 hover |
| `--cinnabar-ink` | `#8a321e` | 朱砂系文字（soft chip） |
| `--cinnabar-soft` | `#f4e5de` | 朱砂浅底 |
| `--gold` | `#b08a4f` | 暗面点缀、装饰线 |
| `--gold-deep` | `#8f6d38` | 亮面上金色文字 |
| `--gold-soft` | `#f0e7d3` | 演示模式徽标底 |
| `--sage` | `#64766a` | 灰绿中性强调 |
| `--ok` / `--ok-soft` | `#3f6b52` / `#e6eee8` | 成功 |
| `--warn` / `--warn-soft` | `#a56f1f` / `#f4ebd7` | 警告 |
| `--danger` / `--danger-soft` | `#b23f2b` / `#f6e4df` | 危险 / 错误 |

规则：状态色（ok / warn / danger）与强调色（cinnabar / gold / sage）各司其职。**不要**用红色表达除"主要行动"和"危险"之外的情绪。

### 2.4 线、阴影、圆角

- 分隔线：`--line` `rgba(34,32,27,.1)`（常规）、`--line-soft` `.065`（表格行）、`--line-strong` `.17`（输入框）；暖色发丝线 `--hairline-warm` `rgba(176,138,79,.35)` 只用于装饰分隔（`.ornament-rule`、`.hairline-warm`）。
- 阴影都是暖灰投影，层级：`--shadow-sm`（微浮）→ `--shadow-card`（卡片）→ `--shadow-pop`（弹层/抽屉）。`--shadow-focus` 是朱砂 20% 扩散环，配合输入框/按钮焦点。
- 圆角阶梯：`--r-xs 6 / --r-sm 9 / --r-md 12 / --r-lg 16 / --r-xl 20 / --r-pill 999`。控件默认圆角：按钮 10px、输入框 10px、卡片 16px、chip/badge 24px 高的 999px。

## 3. 字体与排版

- **装载**：`@fontsource-variable/noto-serif-sc` 与 `@fontsource-variable/noto-sans-sc` 在 [nuxt.config.ts](../apps/web/nuxt.config.ts) 中本地引入，无外部字体请求。
- **变量**：`--font-serif`（标题、品牌、卡片标题、空状态标题）、`--font-sans`（UI、正文 14.5px / 1.65）、`--font-mono`（代码、数字，辅助类 `.mono`）。
- **数字**：金额、用量、统计一律 `.tabular`（`font-variant-numeric: tabular-nums`），表格右对齐数字列用 `.table .num`。
- **眉题（eyebrow）**：`.eyebrow` —— 11px、字距 0.2em、大写、左侧带 20px 朱砂短横线；暗面用 `.eyebrow.on-dark`（金线）。这是页面/区块的开场语言。
- **标题基线**：h1–h6 全部 serif / 600 / 行高 1.28 / 字距 0.015em / `text-wrap: balance`。
- **选择与焦点**：文本选中是朱砂 20% 底；`:focus-visible` 是 2px 朱砂描边 + 2px offset（暗面组件用金色描边）。

## 4. 布局骨架

```
┌─────────────┬──────────────────────────────┐
│  sidebar    │  topbar (64px, sticky, 毛玻璃) │
│  256px      ├──────────────────────────────┤
│  深林       │  .page: max 1240px,          │
│             │  34px 40px 72px 内边距         │
└─────────────┴──────────────────────────────┘
```

- Shell 主区背景叠了两层极淡金/朱砂径向晕染（右上角金、左下角朱砂），让纸面不是死平的米白。
- `.page` 为标准内容容器；窄栏阅读场景（文档正文）用 `.page-narrow`（960px）。
- 断点：**1024px** 收紧页边距；**768px** 侧边栏收起为抽屉（`translateX(-103%)` + scrim 46% 深林黑 + blur），topbar 显示汉堡按钮；**1180px** 隐藏 topbar 的日期与说明文字；**400px** 新建文档按钮收成图标。
- 短屏（max-height 700px）隐藏侧边栏的"写作提示"卡。

## 5. 核心组件类速查

真源是 main.css，以下是选型约定（什么时候用哪个）：

### 按钮（`.btn` + 变体）
- `.btn-primary` 朱砂实心 —— 每屏只放一个主行动（如"新建文档"）。
- `.btn-ink` 深林实心 —— 次要重行动，仅在需要压过 outline 时使用。
- `.btn-outline` 白底细线 —— 默认次按钮。
- `.btn-ghost` 无声 —— 表格行内、工具栏图标化操作。
- `.btn-soft` 朱砂浅底 —— AI 相关的轻行动（续写、润色），与 AI 语境绑定。
- `.btn-danger` / `.btn-danger-solid` —— 删除类；幽灵红用于列表行，实心红用于确认弹窗。
- `.btn-link` —— 行内文字链接，朱砂，hover 加下划线。
- 尺寸：`.btn-sm` 32px / 默认 40px / `.btn-lg` 46px；图标按钮 `.btn-icon` 36px。
- 微交互：`:active` 下移 0.5px；disabled 降透明度到 0.55；`.link-arrow` hover 时箭头间距 5→8px。

### 表单（`.field` / `.label` / `.input` / `.select` / `.textarea`）
- 输入框高 42px，聚焦时朱砂边 + `--shadow-focus` 环 + 底色调到 `#fffefb`。
- 校验错误用 `aria-invalid="true"`（危险色边）+ `.field-error` 文案；辅助说明用 `.field-hint`。
- 所有输入必须关联 `<label>`；`.label .optional` 标注选填。

### 卡片（`.card` + 修饰）
- 默认：`--surface` 底、`--line` 边、16px 圆角、`--shadow-card`。
- `.card-flat` 去阴影（嵌入面板时用）；`.card-warm` 暖渐变底（强调卡）；`.card-pad` 24px / `.card-pad-sm` 18px 内边距。
- 卡片头部用 `.card-head` + `.card-title`（serif 18px）+ `.card-subtitle`。

### 标签与状态
- `.chip`（24px 高药丸）：分类、实体标签；配色 `chip-cinnabar / chip-gold / chip-sage / chip-forest / chip-plain`。
- `.badge`（6px 角标）：计数、小状态；`badge-ok / badge-danger / badge-warn / badge-muted`。
- `.status`：带 6px 圆点的状态行；`status-warn` 的圆点带 1.4s 呼吸脉冲。
- 演示模式徽标（topbar）：`.topbar__demo`，金底金字 + 金点——**demo 内容必须有此标注**。

### 反馈
- `.alert`：`alert-error / alert-warn / alert-info / alert-success`，左图标右文字。
- `.spinner` / `.spinner-lg`：任何异步按钮内嵌 spinner。
- `.skeleton` / `.skeleton-line` / `.skeleton-title`：首屏加载骨架屏（1.5s shimmer）。
- `.progress`：配额进度，默认朱砂渐变；`.is-high` 转 warn 金棕、`.is-full` 转 danger 深红。
- `.empty` / `.empty-title` / `.empty-text`：所有数据列表的空状态，标题用 serif。

### 表格
- `.table-wrap` 横向滚动包裹；`.table` 13px、表头 11px 字距 0.12em 大写感；`.table-hover` 行 hover 2.5% 黑；数字列 `.num`。

## 6. 品牌与印章

- 标识是一枚 64×64 朱砂圆角印章（`.brand__seal`，SVG：朱砂底 + 米白"D" + 金点），组件 [BrandMark.vue](../apps/web/app/components/ui/BrandMark.vue)。
- 字标 "DeepWrite" 用 serif 700；tagline「研究与写作，在同一张纸上发生」10.5px / 字距 0.14em。
- `tone="ink"` 用于纸面，`tone="light"` 用于深林面板（侧边栏、登录页）。
- 登录页的编辑面板（[AuthEditorial.vue](../apps/web/app/components/auth/AuthEditorial.vue)）是品牌情绪的完整呈现：深林渐变 + 金色光晕 + 巨型 "D." 水印（4.5% 透明度）+ 右侧书脊竖排字 + "DeepWrite 手记"引用卡。新的暗色营销块应复用这套语汇，不要另造。

## 7. 动效与可访问性

- 动效一律 0.14–0.28s ease；页面切换 `.page-enter` 上浮 6px / 0.18s；抽屉用 `cubic-bezier(0.22,1,0.36,1)`。
- `prefers-reduced-motion: reduce` 全局关闭动画与平滑滚动。
- 所有交互元素有 `:focus-visible` 样式；模态框、抽屉支持 Esc 关闭；`aria-current="page"` 标记当前导航；装饰图标 `aria-hidden="true"`。
- 正文对比度满足 4.5:1；禁用态只降透明度不改色相。
- IME 组合态不发送（SSE 输入框），见前端规约。

## 8. 边界与禁止事项

1. **只改 token，不硬编码色值**。组件里出现 `#xxx` 必须是 token 里已有的映射或本文件 §2 登记过的值（如 `.btn-primary` 的投影色）。新增颜色先加 token 再用。
2. **不引入新 UI 框架**（Tailwind / Element / Naive 等）；scoped CSS 只允许写特征样式，不允许重定义 token 或重复造已有类。
3. **朱砂是稀缺资源**：一个页面主行动按钮 ≤ 1 个；不要把朱砂用在装饰、高亮文本、图表普通系列上。
4. **图表配色**：复用 token（cinnabar / gold / sage / ok），不要随机取色；超过 4 个系列时用深林灰阶递进。
5. **不做**：亮渐变按钮、毛玻璃浮于毛玻璃、大圆角卡片（>20px）、emoji 图标、拟物阴影、亮蓝/亮紫点缀。
6. **AI 生成文本**一律按文本渲染；demo 内容必须打标（`demo_mode`）；引用卡显示标题/摘录 + 链接（`rel="noopener noreferrer"`）。
7. 字体只走本地 @fontsource；不加载外部 webfont。
