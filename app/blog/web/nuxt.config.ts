// https://nuxt.com/docs/api/configuration/nuxt-config
export default defineNuxtConfig({
  compatibilityDate: '2025-07-15',
  devtools: { enabled: false },

  app: {
    head: {
      htmlAttrs: {
        lang: 'zh-CN',
      },
      meta: [
        { charset: 'utf-8' },
        { name: 'viewport', content: 'width=device-width, initial-scale=1' },
        { name: 'color-scheme', content: 'light dark' },
      ],
      link: [
        { rel: 'alternate', type: 'application/rss+xml', title: 'RSS Feed', href: '/rss.xml' },
        { rel: 'alternate', type: 'application/atom+xml', title: 'Atom Feed', href: '/atom.xml' },
      ],
    },
  },

  css: [
    'katex/dist/katex.min.css',
    '~/assets/css/color.css',
    '~/assets/css/font.css',
    '~/assets/css/main.css',
    '~/assets/css/article.css',
    '~/assets/css/reusable.css',
    '~/assets/css/animation.css',
    '~/assets/css/studio.css',
  ],

  runtimeConfig: {
    internalApiBase: process.env.BLOG_INTERNAL_API_BASE || 'http://127.0.0.1:10030',
    public: {
      siteOrigin: process.env.BLOG_PUBLIC_ORIGIN || 'https://blog.plateau.localhost:8443',
    },
  },

  vite: {
    server: {
      allowedHosts: true,
    },
  },
})
