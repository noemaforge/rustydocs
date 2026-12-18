import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

const base = '/rustydocs';

export default defineConfig({
  site: 'https://noemaforge.github.io',
  base,
  trailingSlash: 'always',
  integrations: [
    starlight({
      title: 'Rustydocs',
      description: 'Find stale sections in your documentation with Git history.',
      logo: { src: './src/assets/rustydocs.svg', alt: '' },
      favicon: '/favicon.svg',
      components: { Hero: './src/components/ScanDemo.astro' },
      customCss: ['./src/styles/theme.css'],
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/noemaforge/rustydocs' }],
      editLink: { baseUrl: 'https://github.com/noemaforge/rustydocs/edit/main/site/' },
      head: [{
        tag: 'link',
        attrs: { rel: 'describedby', href: `${base}/llms.txt` },
      }, {
        tag: 'link',
        attrs: {
          rel: 'stylesheet',
          href: 'https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;600&family=Schibsted+Grotesk:wght@400;500;600;700;800&display=swap',
        },
      }],
      expressiveCode: {
        themes: ['github-dark-default', 'github-light-default'],
        styleOverrides: { codeFontFamily: 'var(--sl-font-mono)', borderRadius: '0.6rem' },
      },
      sidebar: [
        { label: 'Start here', items: ['quickstart', 'installation', 'reports'] },
        { label: 'Guides', items: ['profiles', 'includes', 'github-actions', 'troubleshooting'] },
        { label: 'Reference', items: ['cli', 'configuration', 'json', 'release-notes'] },
      ],
    }),
  ],
});
