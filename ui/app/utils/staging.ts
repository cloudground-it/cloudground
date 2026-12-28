import type { GuardReport, GuardSample, StagingCompare, StagingItem } from '~/types'

/** A copy's address label: lower case, digits and hyphens, at most 30. */
export function stagingSlug(name: string): string {
  return name.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase()
    .replace(/[^a-z0-9]+/g, '-').slice(0, 30).replace(/^-+|-+$/g, '')
}

/** The address of a copy: staging.<domain> for the first, then one of its own. */
export const stagingDomain = (slug: string, domain: string) => slug ? `staging-${slug}.${domain}` : `staging.${domain}`

/**
 * What the operator decided, by item: which version production will have.
 * Something changed only in the copy goes in unless it is left out;
 * something changed on both sides has no answer until one is given.
 */
export type StagingChoices = Record<string, 'copy' | 'production'>

export function defaultChoices(items: StagingItem[]): StagingChoices {
  const out: StagingChoices = {}
  for (const it of items) if (it.side === 'copy') out[it.id] = 'copy'
  return out
}

/** An item's name: the site's own top folder has none. */
export const stagingName = (name: string, t: (key: string) => string) => name === '.' ? t('staging.review.mainFolder') : name

/** The files of an item that would go to production. */
export const incomingFiles = (it: StagingItem) => it.files.filter(f => f.copy)

export interface StagingPlan {
  items: StagingItem[]
  /** Files left out of an item that is not merged as a whole. */
  left: Record<string, string[]>
  undecided: StagingItem[]
  files: number
  media: number
  bytes: number
}

/** What a merge would do with these choices. */
export function stagingPlan(cmp: StagingCompare | null, choices: StagingChoices, left: Record<string, string[]>): StagingPlan {
  const plan: StagingPlan = { items: [], left: {}, undecided: [], files: 0, media: 0, bytes: 0 }
  for (const it of cmp?.items ?? []) {
    if (it.side === 'production') continue
    const choice = choices[it.id]
    if (!choice) {
      plan.undecided.push(it)
      continue
    }
    if (choice === 'production') continue
    const out = it.whole ? [] : (left[it.id] ?? [])
    const n = it.files_total - it.files.filter(f => !f.copy).length - out.length
    if (n <= 0 && !it.whole) continue
    plan.items.push(it)
    if (out.length) plan.left[it.id] = out
    if (it.group === 'media') plan.media += n
    else plan.files += n
    plan.bytes += it.bytes ?? 0
  }
  return plan
}

export interface DiffLine { kind: 'same' | 'added' | 'removed', text: string, a?: number, b?: number }

/**
 * A line diff of two texts, longest common subsequence after the common
 * start and end are cut. Past `limit` cells it says null: the caller shows
 * the two versions without marks.
 */
export function lineDiff(before: string, after: string, limit = 4_000_000): DiffLine[] | null {
  const a = before.split('\n')
  const b = after.split('\n')
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let end = 0
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++
  const x = a.slice(start, a.length - end)
  const y = b.slice(start, b.length - end)
  if (x.length * y.length > limit) return null
  const w = y.length + 1
  const len = new Uint32Array((x.length + 1) * w)
  for (let i = x.length - 1; i >= 0; i--) {
    for (let j = y.length - 1; j >= 0; j--) {
      len[i * w + j] = x[i] === y[j] ? len[(i + 1) * w + j + 1]! + 1 : Math.max(len[(i + 1) * w + j]!, len[i * w + j + 1]!)
    }
  }
  const out: DiffLine[] = []
  for (let i = 0; i < start; i++) out.push({ kind: 'same', text: a[i]!, a: i + 1, b: i + 1 })
  let i = 0
  let j = 0
  while (i < x.length || j < y.length) {
    if (i < x.length && j < y.length && x[i] === y[j]) {
      out.push({ kind: 'same', text: x[i]!, a: start + i + 1, b: start + j + 1 })
      i++
      j++
    } else if (i < x.length && (j >= y.length || len[(i + 1) * w + j]! >= len[i * w + j + 1]!)) {
      out.push({ kind: 'removed', text: x[i]!, a: start + ++i })
    } else {
      out.push({ kind: 'added', text: y[j]!, b: start + ++j })
    }
  }
  for (let k = end; k > 0; k--) out.push({ kind: 'same', text: a[a.length - k]!, a: a.length - k + 1, b: b.length - k + 1 })
  return out
}

/** The diff's changed lines with `around` lines of context; null marks a cut. */
export function diffHunks(lines: DiffLine[], around = 3): (DiffLine | null)[] {
  const keep = new Uint8Array(lines.length)
  lines.forEach((l, i) => {
    if (l.kind !== 'same') keep.fill(1, Math.max(0, i - around), Math.min(lines.length, i + around + 1))
  })
  const out: (DiffLine | null)[] = []
  lines.forEach((l, i) => {
    if (keep[i]) out.push(l)
    else if (i === 0 || keep[i - 1]) out.push(null)
  })
  return out
}

/** A page that stopped a merge: its status, or its time in milliseconds, on each side. */
export interface BlockedPage { path: string, why: 'status' | 'errors' | 'slower', copy: number, production: number }

/**
 * Why its measurements stopped a merge, and the pages that did. Pages that
 * answer wrong come alone: they are what has to be fixed.
 */
export function mergeBlocked(g?: GuardReport): { kind: 'blocked' | 'unsure' | 'slower' | 'heavier', pages: BlockedPage[] } {
  if (!g) return { kind: 'blocked', pages: [] }
  const at = (list: GuardSample[] | undefined, path: string) => list?.find(s => s.path === path)
  const wrong = (g.broken ?? []).map((path): BlockedPage => {
    const [now, was] = [at(g.candidate, path)?.status, at(g.baseline, path)?.status]
    return { path, why: now && was && now !== was ? 'status' : 'errors', copy: now ?? 0, production: was ?? 0 }
  })
  if (wrong.length) return { kind: 'blocked', pages: wrong }
  if (g.verdict === 'inconclusive') return { kind: 'unsure', pages: [] }
  const ms = (s?: GuardSample) => Math.round(s?.p50_ms ?? 0)
  const slow = (g.paths ?? [])
    .filter(p => p.median_ratio > 1 + (g.thresholds?.max_slowdown_pct ?? 10) / 100 && p.median_delta_ms >= (g.thresholds?.min_slowdown_ms ?? 25))
    .map((p): BlockedPage => ({ path: p.path, why: 'slower', copy: ms(at(g.candidate, p.path)), production: ms(at(g.baseline, p.path)) }))
  if (slow.length) return { kind: 'slower', pages: slow }
  // A report from before v1.3.0 does not name the pages that answer wrong.
  return { kind: g.broken || g.paths?.length ? 'heavier' : 'blocked', pages: [] }
}
