<script setup lang="ts">
/**
 * One staging copy (internal/api SPEC §3.7): how to get into it, what it
 * would change in production, what production changed meanwhile, and the
 * merges made from it.
 */
import type { DropdownMenuItem } from '@nuxt/ui'
import type { StagingCompare, StagingCopies, StagingCopy, StagingMerge } from '~/types'
import StagingMergeDialog from '~/components/StagingMergeDialog.vue'
import StagingUpdateDialog from '~/components/StagingUpdateDialog.vue'
import StagingRenameDialog from '~/components/StagingRenameDialog.vue'

const { t, locale } = useI18n()
const api = useApi()
const route = useRoute()
const { canManage } = useAuth()
const { busy, run } = useAction()
const confirm = useConfirm()
const { site } = useCurrentSite()
const overlay = useOverlay()

const copyID = computed(() => Number(route.params.copy))
const base = computed(() => `/api/sites/${site.value.id}/stagings/${copyID.value}`)
const { data, refresh } = useLive(() => api.get<StagingCopies>(`/api/sites/${site.value.id}/stagings`), {
  on: { types: ['site.', 'staging.', 'task.finished'] },
  fallbackMs: 10000
})
const found = computed(() => data.value?.copies.find(c => c.id === copyID.value) ?? null)
// The template shows nothing that reads it until there is one.
const copy = computed(() => found.value as StagingCopy)
watch(data, (d) => { if (d && !found.value) void navigateTo(`/sites/${site.value.id}/staging`, { replace: true }) })

const { data: merges, refresh: refreshMerges } = useLive(() => api.get<StagingMerge[]>(`${base.value}/merges`), {
  on: { types: ['staging.', 'task.finished'] },
  fallbackMs: 4000
})

// The comparison walks both trees: it is made when the page opens and when
// it is asked for, never on an event.
const compare = ref<StagingCompare | null>(null)
const comparing = ref(false)
const compareError = ref('')
const choices = ref<StagingChoices>({})
const left = ref<Record<string, string[]>>({})
const tables = ref<string[]>([])
async function look() {
  comparing.value = true
  compareError.value = ''
  try {
    const c = await api.get<StagingCompare>(`${base.value}/compare`)
    compare.value = c
    // Answers already given stay, for what is still there.
    const kept = Object.fromEntries(Object.entries(choices.value).filter(([id]) => c.items.some(i => i.id === id && i.side !== 'production')))
    choices.value = { ...defaultChoices(c.items), ...kept }
    // A table just merged is the same on both sides, and is no longer listed.
    tables.value = tables.value.filter(n => c.tables.some(x => x.name === n && !x.protected && (x.side === 'copy' || x.side === 'both')))
  } catch (e) {
    compareError.value = errorMessage(e)
  } finally {
    comparing.value = false
  }
}
watch(() => !!found.value && !found.value.busy && found.value.status === 'active', (ready, before) => {
  if (ready && !before) void look()
}, { immediate: true })

const plan = computed(() => stagingPlan(compare.value, choices.value, left.value))
const nothing = computed(() => !!compare.value && !compare.value.items.some(i => i.side !== 'production') && !compare.value.tables.some(x => !x.protected && x.side && x.side !== 'production'))
const behind = computed(() => compare.value?.items.filter(i => i.side === 'production') ?? [])
const picked = computed(() => plan.value.items.length + tables.value.length)
const summary = computed(() => {
  const p = plan.value
  const out: string[] = []
  if (p.files) out.push(t('staging.bar.files', { n: fmtNumber(p.files) }, p.files))
  if (p.media) out.push(t('staging.bar.media', { n: fmtNumber(p.media) }, p.media))
  if (tables.value.length) out.push(t('staging.review.tables', { n: tables.value.length }, tables.value.length))
  return out.join(' · ') || t('staging.bar.nothing')
})

// The newest merge stays above the comparison until it is put away.
const put = ref(0)
const current = computed(() => {
  const m = merges.value?.[0]
  if (!m || m.id === put.value) return null
  const recent = Date.now() - new Date(m.created_at).getTime() < 60 * 60_000
  return m.status === 'running' || m.status === 'undoing' || (recent && m.status !== 'undone') ? m : null
})

const mergeDialog = overlay.create(StagingMergeDialog)
async function merge() {
  if (!compare.value) return
  if (await mergeDialog.open({ site: site.value, copy: copy.value, compare: compare.value, plan: plan.value, tables: tables.value })) await Promise.all([refreshMerges(), refresh()])
}
async function force(m: StagingMerge) {
  if (!await confirm({ title: t(m.guard?.verdict === 'inconclusive' ? 'staging.status.forceUnsure' : 'staging.status.forceTitle'), description: t('staging.status.forceHint'), confirmLabel: t('staging.merge.action') })) return
  if (await run(() => api.post(`${base.value}/merges/${m.id}/force`), t('staging.merge.started'))) await refreshMerges()
}
async function undo(m: StagingMerge) {
  if (!await confirm({ title: t('staging.undo.title', { domain: site.value.domain }), description: m.tables.length ? t('staging.undo.hintTables') : t('staging.undo.hint'), confirmLabel: t('staging.undo.action') })) return
  if (await run(() => api.post(`${base.value}/merges/${m.id}/undo`), t('staging.undo.started'))) await refreshMerges()
}
const updateDialog = overlay.create(StagingUpdateDialog)
async function update() {
  if (await updateDialog.open({ site: site.value, copy: copy.value, compare: compare.value })) await refresh()
}

const creds = ref<{ url: string, user: string, password: string } | null>(null)
const showPassword = ref(false)
watch(() => found.value?.id, async (id) => {
  creds.value = id && canManage.value ? await api.get<{ url: string, user: string, password: string }>(`${base.value}/credentials`).catch(() => null) : null
}, { immediate: true })

const renameDialog = overlay.create(StagingRenameDialog)
async function rename() {
  if (await renameDialog.open({ url: base.value, name: copy.value.name })) await refresh()
}
async function remove() {
  const c = copy.value
  const ok = await confirm({ title: t('staging.remove.title', { copy: c.name }), description: t('staging.remove.hint'), danger: true, typed: c.domain, confirmLabel: t('common.delete') })
  if (ok && await run(() => api.del(base.value), t('site.deleting'))) await navigateTo(`/sites/${site.value.id}/staging`)
}
const menu = computed<DropdownMenuItem[][]>(() => [
  [{ label: t('staging.page.rename'), icon: 'i-cg-edit', onSelect: () => void rename() }],
  [{ label: t('staging.remove.action'), icon: 'i-cg-trash', color: 'error', onSelect: () => void remove() }]
])

const statusColor = { running: 'info', done: 'success', blocked: 'error', failed: 'error', undoing: 'info', undone: 'neutral' } as const
const mergeLine = (m: StagingMerge) => [
  m.items.map(n => stagingName(n, t)).join(', '),
  m.tables.length ? t('staging.review.tables', { n: m.tables.length }, m.tables.length) : ''
].filter(Boolean).join(' · ')
</script>

<template>
  <NuxtLink :to="`/sites/${site.id}/staging`" class="-mb-2 inline-flex w-fit items-center gap-1.5 text-sm text-muted hover:text-highlighted">
    <UIcon name="i-cg-arrow-left" class="size-4" aria-hidden="true" />{{ t('staging.page.back') }}
  </NuxtLink>
  <USkeleton v-if="!found" class="h-40" />
  <template v-else>
    <PanelSection :title="copy.name" :description="t('staging.page.synced', { date: fmtMoment(copy.synced_at, locale) })" icon="i-cg-staging">
      <template #actions>
        <UButton :to="`https://${copy.domain}/`" target="_blank" trailing-icon="i-cg-external-link" color="neutral" variant="outline" :label="t('site.visit')" />
        <UButton :to="`/sites/${copy.id}`" color="neutral" variant="outline" icon="i-cg-settings" :label="t('staging.page.manage')" />
        <UDropdownMenu v-if="canManage" :items="menu" :content="{ align: 'end' }">
          <UButton icon="i-cg-more-horizontal" color="neutral" variant="outline" square :aria-label="t('common.more')" />
        </UDropdownMenu>
      </template>
      <dl class="m-0 grid gap-x-8 gap-y-3 sm:grid-cols-3">
        <div class="min-w-0">
          <dt class="text-[13px] text-muted">
            {{ t('staging.create.address') }}
          </dt>
          <dd class="mono m-0 flex items-center gap-1.5 text-[13px] text-highlighted">
            <span class="break-all">{{ copy.domain }}</span><CopyButton :value="copy.domain" />
          </dd>
        </div>
        <template v-if="creds">
          <div class="min-w-0">
            <dt class="text-[13px] text-muted">
              {{ t('staging.page.user') }}
            </dt>
            <dd class="mono m-0 flex items-center gap-1.5 text-[13px] text-highlighted">
              {{ creds.user }}<CopyButton :value="creds.user" />
            </dd>
          </div>
          <div class="min-w-0">
            <dt class="text-[13px] text-muted">
              {{ t('common.password') }}
            </dt>
            <dd class="mono m-0 flex items-center gap-1.5 text-[13px] text-highlighted">
              <span class="truncate">{{ showPassword ? creds.password : '••••••••••••' }}</span>
              <UButton size="xs" color="neutral" variant="ghost" square :icon="showPassword ? 'i-cg-eye-off' : 'i-cg-eye'" :aria-label="t('common.show')" @click="showPassword = !showPassword" />
              <CopyButton :value="creds.password" />
            </dd>
          </div>
        </template>
      </dl>
    </PanelSection>

    <StagingMergeStatus v-if="current" :merge="current" :domain="site.domain" :can-manage="canManage" :busy="busy" @undo="undo(current)" @force="force(current)" @dismiss="put = current.id" />

    <PanelSection v-if="copy.busy && copy.busy !== 'merging'" :title="t(`staging.busy.${copy.busy}`)" :description="t(`staging.busy.${copy.busy}Hint`)" icon="i-cg-sync" flush>
      <TaskFeed :site-id="site.id" :limit="1" />
    </PanelSection>

    <template v-else-if="copy.status === 'active' && !(current && current.status === 'running')">
      <PanelSection :title="t('staging.page.merge')" :description="compare?.baseline_at ? t('staging.page.mergeHint', { date: fmtMoment(compare.baseline_at, locale) }) : t('staging.page.mergeHintNoBase')" icon="i-cg-git-merge" flush>
        <template #actions>
          <span v-if="compare && !comparing" class="text-[13px] text-muted">{{ t('staging.page.compared', { ago: fmtAgo(compare.at, locale) }) }}</span>
          <UButton icon="i-cg-refresh" color="neutral" variant="outline" size="sm" :loading="comparing" :label="t('staging.page.again')" @click="look" />
        </template>
        <div v-if="compareError" class="p-4 sm:px-5">
          <UAlert color="error" variant="subtle" icon="i-cg-alert-circle" :title="compareError" />
        </div>
        <div v-else-if="!compare" class="flex items-center gap-3 px-4 py-6 text-sm text-muted sm:px-5">
          <UIcon name="i-cg-loader" class="size-5 animate-spin motion-reduce:animate-none" aria-hidden="true" />{{ t('staging.page.comparing') }}
        </div>
        <template v-else>
          <div v-if="(!compare.baseline_at && !nothing) || compare.truncated" class="flex flex-col gap-3 border-b border-default p-4 sm:px-5">
            <UAlert v-if="!compare.baseline_at && !nothing" color="warning" variant="subtle" icon="i-cg-info" :title="t('staging.page.noBase')" :description="t('staging.page.noBaseHint')" />
            <UAlert v-if="compare.truncated" color="warning" variant="subtle" :description="t('staging.page.truncated')" />
          </div>
          <UEmpty v-if="nothing" icon="i-cg-check-circle" :title="t('staging.page.nothing')" :description="t('staging.page.nothingHint')" />
          <template v-else>
            <StagingReview v-model:choices="choices" v-model:left="left" v-model:tables="tables" :site="site" :copy="copy" :compare="compare" :disabled="!canManage" />
            <!-- Stuck to the window's edge: the page scrolls inside a padded body (app.config, dashboardPanel). -->
            <div v-if="canManage" class="sticky -bottom-10 z-10 sm:-bottom-12 flex flex-wrap items-center justify-between gap-x-6 gap-y-2.5 border-t border-default bg-default px-4 py-3 sm:px-5">
              <div class="min-w-0" aria-live="polite">
                <p class="m-0 text-sm font-medium text-highlighted">
                  {{ summary }}
                </p>
                <p v-if="plan.undecided.length" class="m-0 text-[13px] text-cg-warn">
                  {{ t('staging.bar.undecided', { n: plan.undecided.length }, plan.undecided.length) }}
                </p>
                <p v-else class="m-0 text-[13px] text-muted">
                  {{ t('staging.bar.to', { domain: site.domain }) }}
                </p>
              </div>
              <UButton color="primary" variant="solid" icon="i-cg-git-merge" :label="t('staging.merge.action')" :disabled="!picked || !!plan.undecided.length" class="w-full sm:w-auto" @click="merge" />
            </div>
          </template>
        </template>
      </PanelSection>

      <PanelSection :title="t('staging.update.section')" :description="behind.length ? t('staging.update.behind') : t('staging.update.level')" icon="i-cg-sync">
        <template v-if="behind.length" #default>
          <ul class="m-0 list-none divide-y divide-default border-y border-default p-0">
            <li v-for="it in behind" :key="it.id" class="flex flex-wrap items-baseline justify-between gap-x-6 py-2 text-sm">
              <span class="font-medium text-highlighted">{{ stagingName(it.name, t) }}</span>
              <span class="text-[13px] text-muted">{{ it.versions?.base && it.versions.production && it.versions.base !== it.versions.production
                ? t('staging.review.version', { from: it.versions.base, to: it.versions.production })
                : it.production === 'added' ? t('staging.review.new') : it.production === 'removed' ? t('staging.review.removed') : t('staging.review.files', { n: it.files_total }, it.files_total) }}</span>
            </li>
          </ul>
        </template>
        <template v-if="canManage" #footer>
          <UButton color="neutral" variant="outline" icon="i-cg-sync" :label="t('staging.update.open')" @click="update" />
        </template>
      </PanelSection>
    </template>

    <PanelSection v-if="merges?.length" :title="t('staging.history.title')" :description="t('staging.history.hint')" icon="i-cg-history" flush>
      <ol class="m-0 list-none divide-y divide-default p-0">
        <li v-for="m in merges" :key="m.id" class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
          <div class="min-w-0 flex-[1_1_16rem]">
            <p class="m-0 text-sm text-highlighted">
              {{ mergeLine(m) }}
            </p>
            <p class="m-0 text-[13px] text-muted">
              {{ fmtMoment(m.created_at, locale) }} · {{ m.actor }}<template v-if="m.status === 'done' && (m.undo === 'newer' || m.undo === 'expired')"> · {{ t(`staging.undo.${m.undo}`) }}</template>
            </p>
          </div>
          <UBadge :color="statusColor[m.status]" variant="subtle" size="sm" :label="t(`staging.history.${m.status}`)" />
          <UButton v-if="canManage && m.undo === 'yes'" size="sm" color="neutral" variant="outline" icon="i-cg-rollback" :label="t('staging.undo.action')" :loading="busy" @click="undo(m)" />
        </li>
      </ol>
    </PanelSection>
  </template>
</template>
