import assert from 'node:assert/strict'
import test from 'node:test'
import { defaultChoices, diffHunks, lineDiff, mergeBlocked, stagingDomain, stagingPlan, stagingSlug } from '../app/utils/staging.ts'

test('a copy\'s name gives its address', () => {
  assert.equal(stagingSlug('  Più veloce! Test 2 '), 'piu-veloce-test-2')
  assert.equal(stagingSlug('a'.repeat(29) + ' b'), 'a'.repeat(29))
  assert.equal(stagingSlug('***'), '')
  assert.equal(stagingDomain('', 'example.com'), 'staging.example.com')
  assert.equal(stagingDomain('redesign', 'example.com'), 'staging-redesign.example.com')
})

const item = (id, side, files, more = {}) => ({ id, group: 'themes', name: id, side, files, files_total: files.length, whole: false, ...more })

test('what a merge takes: the copy\'s changes, decided conflicts, nothing of production\'s', () => {
  const cmp = {
    at: '', tables: [],
    items: [
      item('theme', 'copy', [{ path: 'a', copy: 'modified' }, { path: 'b', copy: 'added' }]),
      item('plugin', 'both', [{ path: 'c', copy: 'modified', production: 'modified' }, { path: 'd', production: 'added' }], { whole: true, group: 'plugins' }),
      item('prod', 'production', [{ path: 'e', production: 'modified' }]),
      item('media', 'copy', [{ path: 'm', copy: 'added' }], { group: 'media', files_total: 40 })
    ]
  }
  const choices = defaultChoices(cmp.items)
  assert.deepEqual(choices, { theme: 'copy', media: 'copy' })
  let p = stagingPlan(cmp, choices, { theme: ['b'] })
  assert.deepEqual(p.undecided.map(i => i.id), ['plugin'])
  assert.deepEqual([p.items.map(i => i.id), p.files, p.media, p.left], [['theme', 'media'], 1, 40, { theme: ['b'] }])
  p = stagingPlan(cmp, { ...choices, plugin: 'copy' }, { theme: ['a', 'b'] })
  assert.deepEqual([p.items.map(i => i.id), p.files, p.undecided.length], [['plugin', 'media'], 1, 0])
  p = stagingPlan(cmp, { ...choices, plugin: 'production' }, {})
  assert.deepEqual(p.items.map(i => i.id), ['theme', 'media'])
})

test('a stopped merge says which pages, and why', () => {
  const slow = {
    verdict: 'block', measured_at: '', thresholds: { max_slowdown_pct: 10, min_slowdown_ms: 25 },
    baseline: [{ path: '/', p50_ms: 58.8, status: 200 }, { path: '/shop/', p50_ms: 80, status: 200 }],
    candidate: [{ path: '/', p50_ms: 219.8, status: 200 }, { path: '/shop/', p50_ms: 84, status: 500 }],
    paths: [{ path: '/', median_ratio: 3.74, median_delta_ms: 160 }, { path: '/shop/', median_ratio: 1.05, median_delta_ms: 4 }]
  }
  assert.deepEqual(mergeBlocked(slow), { kind: 'slower', pages: [{ path: '/', why: 'slower', copy: 220, production: 59 }] })
  // What answers wrong comes before what is slow.
  assert.deepEqual(mergeBlocked({ ...slow, broken: ['/shop/', '/'] }).pages.map(p => [p.path, p.why, p.copy]), [['/shop/', 'status', 500], ['/', 'errors', 200]])
  assert.equal(mergeBlocked({ ...slow, broken: ['/shop/'] }).kind, 'blocked')
  assert.deepEqual(mergeBlocked({ ...slow, verdict: 'inconclusive' }), { kind: 'unsure', pages: [] })
  assert.deepEqual(mergeBlocked({ ...slow, paths: [slow.paths[1]] }), { kind: 'heavier', pages: [] })
  assert.deepEqual(mergeBlocked(undefined), { kind: 'blocked', pages: [] })
})

test('the line diff rebuilds both texts', () => {
  const cases = [['', ''], ['a', 'b'], ['a\nb\nc', 'a\nc'], ['a\nc', 'a\nb\nc'], ['x\na\nb\ny', 'x\nb\na\ny'], ['a\na\na', 'a\na'], ['1\n2\n3\n4', '0\n2\n3\n5\n4\n6']]
  for (const [a, b] of cases) {
    const d = lineDiff(a, b)
    assert.equal(d.filter(l => l.kind !== 'added').map(l => l.text).join('\n'), a)
    assert.equal(d.filter(l => l.kind !== 'removed').map(l => l.text).join('\n'), b)
    d.filter(l => l.a).forEach(l => assert.equal(a.split('\n')[l.a - 1], l.text))
    d.filter(l => l.b).forEach(l => assert.equal(b.split('\n')[l.b - 1], l.text))
  }
  assert.equal(lineDiff('a\nb', 'c\nd', 3), null)
})

test('only the changed lines are shown, with their surroundings', () => {
  const text = Array.from({ length: 30 }, (_, i) => `l${i}`)
  const after = [...text]
  after[15] = 'new'
  const h = diffHunks(lineDiff(text.join('\n'), after.join('\n')), 2)
  assert.deepEqual(h.map(l => l && l.text), [null, 'l13', 'l14', 'l15', 'new', 'l16', 'l17', null])
})
