import {themes as prismThemes} from 'prism-react-renderer';
import type {Config} from '@docusaurus/types';
import type * as Preset from '@docusaurus/preset-classic';

// Docs-only site: the curriculum is served from the site root and there is no landing
// page, blog, or custom React pages. Keep this file boring; the interesting
// decisions live in `docs/` and `authoring/`.
const config: Config = {
  title: 'Backend Engineering Mastery',
  tagline: 'Reason about systems, not tools.',
  favicon: 'img/favicon.svg',

  // GitHub Pages project site, deployed by .github/workflows/deploy-site.yml.
  // `baseUrl` must match the repository name.
  url: 'https://hrtsegv.github.io',
  baseUrl: '/backend-mastery/',

  // A curriculum with hundreds of cross-references must not silently rot.
  onBrokenLinks: 'throw',
  onBrokenAnchors: 'warn',

  markdown: {
    mermaid: true,
    hooks: {
      onBrokenMarkdownLinks: 'throw',
    },
  },
  themes: [
    '@docusaurus/theme-mermaid',
    // Search in the browser: the index is built with the site, so nobody else sees
    // what a reader looks for. It only exists in a build, not with `npm start`.
    [
      '@easyops-cn/docusaurus-search-local',
      {
        hashed: true,
        indexBlog: false,
        docsRouteBasePath: '/',
        highlightSearchTermsOnTargetPage: true,
        searchResultLimits: 10,
        // Without programs, results are sentences. It hardly changes the size of the index
        // (25 MB, 7 MB compressed), which a browser loads when somebody begins to search.
        ignoreCssSelectors: ['pre'],
      },
    ],
  ],

  i18n: {
    defaultLocale: 'en',
    locales: ['en'],
  },

  presets: [
    [
      'classic',
      {
        docs: {
          path: 'docs',
          routeBasePath: '/',
          sidebarPath: './sidebars.ts',
          breadcrumbs: true,
          showLastUpdateTime: false,
        },
        blog: false,
        pages: false,
        theme: {
          customCss: './src/css/custom.css',
        },
      } satisfies Preset.Options,
    ],
  ],

  themeConfig: {
    colorMode: {
      respectPrefersColorScheme: true,
    },
    docs: {
      sidebar: {
        hideable: true,
        autoCollapseCategories: true,
      },
    },
    navbar: {
      title: 'Backend Engineering Mastery',
      items: [
        {to: '/orientation/roadmap', label: 'Roadmap', position: 'left'},
        {to: '/orientation/projects', label: 'Projects', position: 'left'},
        {to: '/orientation/knowledge-map', label: 'Knowledge Map', position: 'left'},
        {to: '/orientation/engineering-checklist', label: 'Checklist', position: 'left'},
      ],
    },
    footer: {
      style: 'dark',
      copyright: 'Backend Engineering Mastery — built incrementally, one module at a time.',
    },
    tableOfContents: {
      minHeadingLevel: 2,
      maxHeadingLevel: 4,
    },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.dracula,
      // go, sql, yaml, json, bash, c, diff, makefile are included by default.
      additionalLanguages: ['go-module', 'protobuf', 'toml', 'docker', 'nginx', 'ini'],
    },
    mermaid: {
      theme: {light: 'neutral', dark: 'dark'},
    },
  } satisfies Preset.ThemeConfig,
};

export default config;
