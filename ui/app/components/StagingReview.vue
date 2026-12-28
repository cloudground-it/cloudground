<script setup lang="ts">
/**
 * What a staging copy would change in production, to look through and
 * choose (internal/api SPEC §3.7): first what changed on both sides and
 * needs an answer, then what changed only in the copy, then the database.
 * What changed only in production is not here: a merge never touches it.
 */
import type { Site, StagingCompare, StagingCopy, StagingFile, StagingItem, StagingTable } from '~/types'
import FileDiffDialog from '~/components/FileDiffDialog.vue'

const props = defineProps<{ site: Site, copy: StagingCopy, compare: StagingCompare, disabled?: boolean }>()
const choices = defineModel<StagingChoices>('choices', { required: true })
const left = defineModel<Record<string, string[]>>('left', { required: true })
const tables = defineModel<string[]>('tables', { required: true })
const { t, locale } = useI18n()

const conflicts = computed(() => props.compare.items.filter(i => i.side === 'both'))
const incoming = computed(() => props.compare.items.filter(i => i.side === 'copy'))
const icon: Record<StagingItem['group'], string> = { core: 'i-brand-wordpress', plugins: 'i-cg-plug', themes: 'i-cg-browser', media: 'i-cg-image', files: 'i-cg-file-code' }
const kindColor = { added: 'success', modified: 'warning', removed: 'error' } as const

const open = ref<string[]>([])
const toggleOpen = (id: string) => { open.value = open.value.includes(id) ? open.value.filter(x => x !== id) : [...open.value, id] }

const count = (files: StagingFile[], side: 'copy' | 'production') => (['modified', 'added', 'removed'] as const)
  .map(k => ({ k, n: files.filter(f => f[side] === k).length })).filter(x => x.n)
  .map(x => t(`staging.files.${x.k}`, { n: x.n }, x.n)).join(', ')
/** What happened to an item on one side: a version, or its files. */
function what(it: StagingItem, side: 'copy' | 'production'): string {
  const v = it.versions
  const now = v?.[side]
  // With no record of how it was, what one side lacks may never have been there.
  if (it[side] === 'removed') return t(props.compare.baseline_at ? 'staging.review.removed' : 'staging.review.absent')
  if (it[side] === 'added') return now ? t('staging.review.newVersion', { v: now }) : t('staging.review.new')
  if (it.group === 'media') return [t('staging.review.media', { n: it.files_total }, it.files_total), it.bytes ? fmtBytes(it.bytes, locale.value) : ''].filter(Boolean).join(', ')
  if (now && v?.base && now !== v.base) return t('staging.review.version', { from: v.base, to: now })
  const files = count(it.files, side)
  return now && it.whole ? t('staging.review.sameVersion', { v: now, files }) : files
}

const set = (id: string, v: 'copy' | 'production') => { choices.value = { ...choices.value, [id]: v } }
function toggleItem(it: StagingItem, on: boolean) {
  set(it.id, on ? 'copy' : 'production')
  left.value = { ...left.value, [it.id]: [] }
}
const outOf = (it: StagingItem) => left.value[it.id] ?? []
const state = (it: StagingItem): boolean | 'indeterminate' => choices.value[it.id] !== 'copy' ? false : outOf(it).length ? 'indeterminate' : true
function toggleFile(it: StagingItem, path: string, on: boolean) {
  const all = incomingFiles(it).map(f => f.path)
  const before = choices.value[it.id] === 'copy' ? outOf(it) : all
  const next = on ? before.filter(p => p !== path) : [...new Set([...before, path])]
  if (next.length === all.length) return toggleItem(it, false)
  set(it.id, 'copy')
  left.value = { ...left.value, [it.id]: next }
}
const fileOn = (it: StagingItem, path: string) => choices.value[it.id] === 'copy' && !outOf(it).includes(path)

const conflictItems = (it: StagingItem) => [
  { value: 'production', label: t('staging.review.keepProduction'), description: what(it, 'production') },
  { value: 'copy', label: t('staging.review.useCopy'), description: what(it, 'copy') }
]

const changed = computed(() => props.compare.tables.filter(x => !x.protected && (x.side === 'copy' || x.side === 'both')))
const groups = computed(() => (['content', 'settings', 'other'] as const).map(g => ({ g, rows: changed.value.filter(x => x.group === g) })).filter(x => x.rows.length))
const unchanged = computed(() => props.compare.tables.filter(x => !x.protected).length - changed.value.length)
const guarded = computed(() => props.compare.tables.filter(x => x.protected).length)
// On a store the table of the pages and products is the orders' too.
const store = computed(() => props.compare.tables.some(x => x.protected && x.name.endsWith('_posts')))
const groupState = (rows: StagingTable[]): boolean | 'indeterminate' => {
  const n = rows.filter(r => tables.value.includes(r.name)).length
  return n === rows.length ? true : n ? 'indeterminate' : false
}
function toggleTables(rows: StagingTable[], on: boolean) {
  const names = rows.map(r => r.name)
  tables.value = on ? [...new Set([...tables.value, ...names])] : tables.value.filter(n => !names.includes(n))
}

const TEXT = /\.(php|css|js|mjs|ts|json|html?|txt|md|svg|xml|ya?ml|twig|scss|less|po|ini|conf|sql|htaccess)$/i
const comparable = (f: StagingFile) => f.copy !== 'removed' && TEXT.test(f.path)
const diff = useOverlay().create(FileDiffDialog)
const showDiff = (f: StagingFile) => void diff.open({ production: props.site.id, copy: props.copy.id, path: f.path })
</script>

<template>
  <div class="flex flex-col">
    <section v-if="conflicts.length" :aria-label="t('staging.review.decide')">
      <header class="border-b border-default bg-muted px-4 py-2.5 sm:px-5">
        <h3 class="m-0 text-sm font-semibold text-highlighted">
          {{ t('staging.review.decide') }}
        </h3>
        <p class="m-0 text-[13px] text-pretty text-muted">
          {{ compare.baseline_at ? t('staging.review.decideHint') : t('staging.review.decideNoBase') }}
        </p>
      </header>
      <ul class="m-0 list-none divide-y divide-default border-b border-default p-0">
        <li v-for="it in conflicts" :key="it.id" class="flex flex-col gap-3 px-4 py-3.5 sm:px-5">
          <div class="flex items-center gap-2.5">
            <UIcon :name="icon[it.group]" class="size-[18px] shrink-0 text-muted" aria-hidden="true" />
            <span class="min-w-0 flex-1 text-sm font-semibold text-highlighted">{{ stagingName(it.name, t) }}<span v-if="it.group !== 'core'" class="font-normal text-muted"> · {{ t(`staging.group.${it.group}`) }}</span></span>
            <UBadge v-if="!choices[it.id]" color="warning" variant="subtle" size="sm" :label="t('staging.review.toDecide')" />
          </div>
          <URadioGroup
            :model-value="choices[it.id]"
            :items="conflictItems(it)"
            :disabled="disabled"
            variant="card"
            :aria-label="stagingName(it.name, t)"
            :ui="{ fieldset: 'grid grid-cols-1 gap-2 sm:grid-cols-2' }"
            @update:model-value="v => set(it.id, v as 'copy' | 'production')"
          />
          <div v-if="it.files.some(comparable)" class="flex flex-wrap items-center gap-x-4 gap-y-1">
            <UButton
              v-for="f in it.files.filter(f => f.copy && f.production && comparable(f)).slice(0, 4)"
              :key="f.path"
              variant="link"
              size="sm"
              :label="t('staging.review.compareFile', { file: f.path.split('/').pop() ?? '' })"
              @click="showDiff(f)"
            />
          </div>
        </li>
      </ul>
    </section>

    <section v-if="incoming.length" :aria-label="t('staging.review.incoming')">
      <header class="border-b border-default bg-muted px-4 py-2.5 sm:px-5">
        <h3 class="m-0 text-sm font-semibold text-highlighted">
          {{ t('staging.review.incoming') }}
        </h3>
        <p class="m-0 text-[13px] text-pretty text-muted">
          {{ t('staging.review.incomingHint') }}
        </p>
      </header>
      <ul class="m-0 list-none divide-y divide-default border-b border-default p-0">
        <li v-for="it in incoming" :key="it.id">
          <div class="flex items-center gap-3 px-4 py-3 sm:px-5">
            <UCheckbox :model-value="state(it)" :disabled="disabled" :aria-label="stagingName(it.name, t)" @update:model-value="v => toggleItem(it, v === true)" />
            <UIcon :name="icon[it.group]" class="size-[18px] shrink-0 text-muted" aria-hidden="true" />
            <div class="min-w-0 flex-1">
              <p class="m-0 text-sm font-medium text-highlighted">
                {{ stagingName(it.name, t) }}
              </p>
              <p class="m-0 text-[13px] text-muted">
                {{ it.group === 'core' ? '' : `${t(`staging.group.${it.group}`)} · ` }}{{ what(it, 'copy') }}<template v-if="outOf(it).length"> · {{ t('staging.review.leftOut', { n: outOf(it).length }, outOf(it).length) }}</template>
              </p>
            </div>
            <UBadge v-if="it.copy === 'removed'" color="error" variant="subtle" size="sm" :label="t('staging.review.willRemove')" class="hidden sm:inline-flex" />
            <UButton
              v-if="it.files.length"
              color="neutral"
              variant="ghost"
              size="sm"
              :label="t('staging.review.files', { n: it.files_total }, it.files_total)"
              :trailing-icon="open.includes(it.id) ? 'i-cg-chevron-up' : 'i-cg-chevron-down'"
              :aria-expanded="open.includes(it.id)"
              class="shrink-0"
              @click="toggleOpen(it.id)"
            />
          </div>
          <div v-if="open.includes(it.id)" class="border-t border-default bg-muted">
            <p v-if="it.whole" class="m-0 px-4 pt-2.5 text-[13px] text-muted sm:ps-[4.75rem] sm:pe-5">
              {{ t('staging.review.whole') }}
            </p>
            <ul class="m-0 max-h-80 list-none overflow-y-auto px-4 py-1.5 sm:ps-[4.75rem] sm:pe-5">
              <li v-for="f in it.files" :key="f.path" class="flex items-center gap-3 py-1 text-sm">
                <UCheckbox v-if="!it.whole" :model-value="fileOn(it, f.path)" :disabled="disabled" :aria-label="f.path" @update:model-value="v => toggleFile(it, f.path, v === true)" />
                <UBadge v-if="f.copy" :color="kindColor[f.copy]" variant="subtle" size="sm" :label="t(`staging.kind.${f.copy}`)" class="w-24 shrink-0" />
                <span class="mono min-w-0 flex-1 truncate text-xs" :title="f.path">{{ f.path }}</span>
                <UButton v-if="comparable(f)" variant="link" size="sm" :label="t('staging.review.see')" :aria-label="t('staging.review.compareFile', { file: f.path })" @click="showDiff(f)" />
              </li>
            </ul>
            <p v-if="it.files_total > it.files.length" class="m-0 px-4 pb-2.5 text-[13px] text-muted sm:ps-[4.75rem] sm:pe-5">
              {{ t('staging.review.moreFiles', { n: it.files_total - it.files.length }, it.files_total - it.files.length) }}
            </p>
          </div>
        </li>
      </ul>
    </section>

    <section v-if="compare.tables.length" :aria-label="t('staging.review.database')">
      <header class="border-b border-default bg-muted px-4 py-2.5 sm:px-5">
        <h3 class="m-0 text-sm font-semibold text-highlighted">
          {{ t('staging.review.database') }}
        </h3>
        <p class="m-0 text-[13px] text-pretty text-muted">
          {{ changed.length ? t('staging.review.databaseHint') : t('staging.review.databaseSame') }}
        </p>
      </header>
      <ul class="m-0 list-none divide-y divide-default p-0">
        <li v-for="{ g, rows } in groups" :key="g">
          <div class="flex items-center gap-3 px-4 py-3 sm:px-5">
            <UCheckbox :model-value="groupState(rows)" :disabled="disabled" :aria-label="t(`staging.tables.${g}`)" @update:model-value="v => toggleTables(rows, v === true)" />
            <UIcon name="i-cg-database" class="size-[18px] shrink-0 text-muted" aria-hidden="true" />
            <div class="min-w-0 flex-1">
              <p class="m-0 text-sm font-medium text-highlighted">
                {{ t(`staging.tables.${g}`) }}
              </p>
              <p class="m-0 text-[13px] text-muted">
                {{ g === 'content' && !rows.some(r => r.name.endsWith('_posts')) ? t('staging.tables.termsHint') : t(`staging.tables.${g}Hint`) }}
              </p>
            </div>
            <UBadge v-if="rows.some(r => r.side === 'both')" color="warning" variant="subtle" size="sm" :label="t('staging.review.alsoProduction')" class="hidden sm:inline-flex" />
            <UButton
              color="neutral"
              variant="ghost"
              size="sm"
              :label="t('staging.review.tables', { n: rows.length }, rows.length)"
              :trailing-icon="open.includes(g) ? 'i-cg-chevron-up' : 'i-cg-chevron-down'"
              :aria-expanded="open.includes(g)"
              class="shrink-0"
              @click="toggleOpen(g)"
            />
          </div>
          <ul v-if="open.includes(g)" class="m-0 list-none border-t border-default bg-muted px-4 py-1.5 sm:ps-[4.75rem] sm:pe-5">
            <li v-for="r in rows" :key="r.name" class="flex flex-wrap items-center gap-x-3 gap-y-0.5 py-1 text-sm">
              <UCheckbox :model-value="tables.includes(r.name)" :disabled="disabled" :label="r.name" :ui="{ label: 'mono text-xs' }" @update:model-value="v => toggleTables([r], v === true)" />
              <span class="ms-auto text-[13px] text-muted">{{ t('staging.review.rows', { copy: fmtNumber(r.rows_copy), production: fmtNumber(r.rows_production) }) }}</span>
            </li>
          </ul>
          <p v-if="tables.some(n => rows.some(r => r.name === n && r.side === 'both')) && compare.tables_at" class="m-0 flex items-start gap-2 border-t border-default bg-cg-warn-tint px-4 py-2.5 text-[13px] text-cg-warn sm:px-5">
            <UIcon name="i-cg-alert-triangle" class="mt-0.5 size-4 shrink-0" aria-hidden="true" />{{ t('staging.review.tableLoss', { date: fmtMoment(compare.tables_at, locale) }) }}
          </p>
        </li>
      </ul>
      <p v-if="unchanged > 0 || guarded" class="m-0 px-4 py-2.5 text-[13px] text-muted sm:px-5" :class="groups.length ? 'border-t border-default' : ''">
        {{ [unchanged > 0 ? t('staging.review.unchanged', { n: unchanged }, unchanged) : '', guarded ? t('staging.review.guarded', { n: guarded }, guarded) : '', store ? t('staging.review.store') : ''].filter(Boolean).join(' ') }}
      </p>
    </section>
  </div>
</template>
