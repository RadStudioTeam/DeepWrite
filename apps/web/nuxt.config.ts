// DeepWrite Web — Nuxt 4 SPA client.
// Production is a static bundle generated with `nuxt generate` and served by nginx,
// which also reverse-proxies /api/** to the Go API. In development Nitro proxies
// /api/** to the local API so cookies stay same-origin.
const API_PROXY_ORIGIN = process.env.DEEPWRITE_API_PROXY || 'http://127.0.0.1:8080'

export default defineNuxtConfig({
  compatibilityDate: '2025-07-15',
  ssr: false,
  devtools: { enabled: false },

  // Nuxt 4 convention: the app lives in app/, static files in public/.
  // Flat auto-import names (AppShell, BrandMark, UiModal...) across all component folders.
  components: [{ path: '~/components', pathPrefix: false }],

  css: [
    '@fontsource-variable/noto-serif-sc/index.css',
    '@fontsource-variable/noto-sans-sc/index.css',
    'katex/dist/katex.min.css',
    '~/assets/css/main.css',
  ],

  app: {
    head: {
      htmlAttrs: { lang: 'zh-CN' },
      // Pages set a short title (e.g. "文档") via useHead and get "文档 · DeepWrite".
      // With no page title, the default renders as "研究与写作，在同一张纸上发生 · DeepWrite".
      title: '研究与写作，在同一张纸上发生',
      titleTemplate: '%s · DeepWrite',
      meta: [
        { charset: 'utf-8' },
        { name: 'viewport', content: 'width=device-width, initial-scale=1, viewport-fit=cover' },
        {
          name: 'description',
          content:
            'DeepWrite 是面向高校教师、研究者与团队的一体化研究与写作工作台：文献精读、知识库问答、AI 辅助写作与团队协作，都在同一张纸上完成。',
        },
        { name: 'theme-color', content: '#1f2a24' },
        { name: 'color-scheme', content: 'light' },
        { property: 'og:title', content: 'DeepWrite · 研究与写作，在同一张纸上发生' },
        { property: 'og:site_name', content: 'DeepWrite' },
        {
          property: 'og:description',
          content: 'AI 写作、文献知识库与研究工作台。',
        },
      ],
      link: [
        { rel: 'icon', type: 'image/svg+xml', href: '/favicon.svg' },
        { rel: 'apple-touch-icon', href: '/favicon.svg' },
      ],
    },
    pageTransition: { name: 'page', mode: 'out-in' },
  },

  nitro: {
    // Dev-only same-origin proxy. Static production uses nginx for /api/**.
    // Nitro strips the matched `/api` prefix before forwarding, so the target
    // carries `/api` back: /api/v1/meta → http://127.0.0.1:8080/api/v1/meta.
    devProxy: {
      '/api': {
        target: `${API_PROXY_ORIGIN}/api`,
        changeOrigin: true,
        prependPath: true,
      },
    },
  },

  typescript: {
    strict: true,
    typeCheck: false,
  },

  vite: {
    build: {
      // Chinese webfont subset chunks are numerous; keep the warning threshold sane.
      chunkSizeWarningLimit: 1600,
    },
  },
})
