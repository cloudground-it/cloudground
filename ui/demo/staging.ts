// The demo's staging copies of shop.example.com: one just in step with
// production, one with a new design in progress.

const HOUR = 3_600_000
const DAY = 24 * HOUR
const ago = (now: number, ms: number) => new Date(now - ms).toISOString()

export const FIRST_COPY = 5
export const DESIGN_COPY = 8
const GB = 1024 ** 3

export function stagingCopies(now: number) {
  return {
    max: 5,
    copies: [
      { id: DESIGN_COPY, name: 'Autumn design', domain: 'staging-autumn.shop.example.com', status: 'active', created_at: ago(now, 15 * DAY), synced_at: ago(now, 15 * DAY), disk_bytes: Math.round(2.1 * GB), changes: { at: ago(now, 2 * HOUR), copy: 5, production: 2, both: 1 } },
      { id: FIRST_COPY, name: 'Staging', domain: 'staging.shop.example.com', status: 'active', created_at: ago(now, 40 * DAY), synced_at: ago(now, 2 * DAY), disk_bytes: Math.round(2.0 * GB), changes: { at: ago(now, 2 * DAY), copy: 0, production: 0, both: 0 } }
    ]
  }
}

const THEME = 'wp-content/themes/shop'
const table = (name: string, group: string, rows: [number, number], side?: string, locked = false) =>
  ({ name, group, rows_copy: rows[0], rows_production: rows[1], protected: locked, ...(side ? { side } : {}) })

const TABLES = (changed: boolean) => {
  const s = (side: string) => changed ? side : undefined
  return [
    table('wp_posts', 'content', [1204, 1198], undefined, true),
    table('wp_postmeta', 'content', [18_402, 18_377], undefined, true),
    table('wp_terms', 'content', [86, 81], s('copy')),
    table('wp_term_taxonomy', 'content', [86, 81], s('copy')),
    table('wp_term_relationships', 'content', [2310, 2284], s('copy')),
    table('wp_options', 'settings', [612, 598], s('both')),
    table('wp_termmeta', 'content', [44, 44]),
    table('wp_links', 'content', [0, 0]),
    table('wp_yoast_indexable', 'other', [1411, 1398]),
    table('wp_users', 'other', [312, 318], undefined, true),
    table('wp_usermeta', 'other', [9120, 9288], undefined, true),
    table('wp_wc_orders', 'other', [4021, 4107], undefined, true)
  ]
}

export function stagingCompare(copy: number, now: number) {
  if (copy !== DESIGN_COPY) return { at: ago(now, 30_000), baseline_at: ago(now, 2 * DAY), tables_at: ago(now, 2 * DAY), items: [], tables: TABLES(false) }
  const media = Array.from({ length: 6 }, (_, i) => ({ path: `wp-content/uploads/2026/12/autumn-${i + 1}.webp`, copy: 'added' }))
  return {
    at: ago(now, 30_000),
    baseline_at: ago(now, 15 * DAY),
    tables_at: ago(now, 15 * DAY),
    items: [
      {
        id: 'plugin:contact-form-demo', digest: 'demo-2408', group: 'plugins', name: 'Contact Form Demo', side: 'both', copy: 'modified', production: 'modified', whole: true,
        versions: { base: '5.8.0', copy: '5.8.0', production: '5.8.2' }, files_total: 9,
        files: [
          { path: 'wp-content/plugins/contact-form-demo/templates/form.php', copy: 'modified', production: 'modified' },
          { path: 'wp-content/plugins/contact-form-demo/assets/form.css', copy: 'modified' },
          { path: 'wp-content/plugins/contact-form-demo/contact-form-demo.php', production: 'modified' }
        ]
      },
      {
        id: 'theme:shop', digest: 'demo-1031', group: 'themes', name: 'Shop', side: 'copy', copy: 'modified', whole: false, versions: { base: '2.3', copy: '2.3', production: '2.3' }, files_total: 5,
        files: [
          { path: `${THEME}/style.css`, copy: 'modified' }, { path: `${THEME}/functions.php`, copy: 'modified' }, { path: `${THEME}/templates/front-page.html`, copy: 'modified' },
          { path: `${THEME}/parts/hero-autumn.html`, copy: 'added' }, { path: `${THEME}/parts/hero-summer.html`, copy: 'removed' }
        ]
      },
      {
        id: 'plugin:woocommerce', digest: 'demo-1897', group: 'plugins', name: 'WooCommerce', side: 'copy', copy: 'modified', whole: true, versions: { base: '9.4.2', copy: '9.5.0', production: '9.4.2' }, files_total: 418,
        files: [{ path: 'wp-content/plugins/woocommerce/woocommerce.php', copy: 'modified' }, { path: 'wp-content/plugins/woocommerce/includes/class-woocommerce.php', copy: 'modified' }, { path: 'wp-content/plugins/woocommerce/readme.txt', copy: 'modified' }]
      },
      { id: 'plugin:gift-cards', digest: 'demo-1709', group: 'plugins', name: 'Gift Cards', side: 'copy', copy: 'added', whole: true, versions: { copy: '1.2.0' }, files_total: 63, files: [{ path: 'wp-content/plugins/gift-cards/gift-cards.php', copy: 'added' }] },
      { id: 'plugin:old-slider', digest: 'demo-1720', group: 'plugins', name: 'Old Slider', side: 'copy', copy: 'removed', whole: true, versions: { base: '3.1', production: '3.1' }, files_total: 27, files: [{ path: 'wp-content/plugins/old-slider/old-slider.php', copy: 'removed' }] },
      { id: 'media:wp-content/uploads/2026/12', digest: 'demo-2811', group: 'media', name: 'uploads/2026/12', side: 'copy', copy: 'modified', whole: false, files_total: 38, bytes: 12_900_000, files: media },
      { id: 'plugin:wordpress-seo', digest: 'demo-2086', group: 'plugins', name: 'Yoast SEO', side: 'production', production: 'modified', whole: true, versions: { base: '24.1', copy: '24.1', production: '24.2' }, files_total: 131, files: [] },
      { id: 'media:wp-content/uploads/2026/11', digest: 'demo-2810', group: 'media', name: 'uploads/2026/11', side: 'production', production: 'modified', whole: false, files_total: 14, bytes: 5_200_000, files: [] }
    ],
    tables: TABLES(true)
  }
}

export function stagingMerges(copy: number, now: number) {
  if (copy !== DESIGN_COPY) return []
  const base = { copy_id: copy, copy_name: 'Autumn design', actor: 'demo@cloudground.it' }
  return [
    { ...base, id: 12, created_at: ago(now, 4 * DAY), status: 'done', stages: ['measure', 'save', 'files', 'verify'], items: ['Shop', 'Product Filters'], tables: [], media: 0, undo: 'newer', restored: true },
    { ...base, id: 9, created_at: ago(now, 9 * DAY), status: 'undone', stages: ['measure', 'save', 'files', 'database', 'verify'], items: ['Shop'], tables: ['wp_options'], media: 0, undo: 'no', restored: true }
  ]
}

const CSS = [
  '/*', 'Theme Name: Shop', 'Version: 2.3', '*/', '', ':root {', '  --accent: #2f5bff;', '  --surface: #ffffff;', '  --radius: 4px;', '}', '',
  'body {', '  background: var(--surface);', '  font-family: system-ui, sans-serif;', '}', '', '.hero {', '  padding: 4rem 1rem;', '  text-align: center;', '}', '',
  '.hero h1 {', '  font-size: 2.5rem;', '}', '', '.button {', '  border-radius: var(--radius);', '  background: var(--accent);', '}', ''
]

/** The files the copy changed, as each side has them. */
export function stagingFile(site: number, path: string): string | null {
  if (!path.endsWith(`${THEME}/style.css`)) return null
  if (site !== DESIGN_COPY) return CSS.join('\n')
  return CSS.join('\n')
    .replace('--accent: #2f5bff;', '--accent: #b4531a;\n  --accent-soft: #fbeee2;')
    .replace('padding: 4rem 1rem;\n  text-align: center;', 'padding: 6rem 1rem;\n  background: var(--accent-soft);')
    .replace('font-size: 2.5rem;', 'font-size: 3rem;\n  text-wrap: balance;')
}
