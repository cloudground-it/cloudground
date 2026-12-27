<script setup lang="ts">
/** A site's staging copies (internal/api SPEC §3.7): one row each. */
import type { StagingCopies, StagingCopy } from '~/types'
import StagingCreateDialog from '~/components/StagingCreateDialog.vue'

const { t, locale } = useI18n()
const api = useApi()
const { canManage } = useAuth()
const { site } = useCurrentSite()
if (site.value.staging_of) await navigateTo(`/sites/${site.value.staging_of}/staging/${site.value.id}`, { replace: true })

const { data, error, refresh } = useLive(() => api.get<StagingCopies>(`/api/sites/${site.value.id}/stagings`), {
  on: { types: ['site.', 'staging.', 'task.finished'] },
  fallbackMs: 10000
})
const copies = computed(() => data.value?.copies ?? [])
const full = computed(() => !!data.value && copies.value.length >= data.value.max)

const dialog = useOverlay().create(StagingCreateDialog)
async function create() {
  if (await dialog.open({ site: site.value, first: !copies.value.length, taken: copies.value.map(c => c.domain) })) await refresh()
}

const busyText = (c: StagingCopy) => c.busy ? t(`staging.busy.${c.busy}`) : ''
function changes(c: StagingCopy): string {
  if (!c.changes) return t('staging.list.notCompared')
  const out: string[] = []
  if (c.changes.copy) out.push(t('staging.list.toMerge', { n: c.changes.copy }, c.changes.copy))
  if (c.changes.production) out.push(t('staging.list.behind', { n: c.changes.production }, c.changes.production))
  return out.join(' · ') || t(c.changes.both ? 'staging.list.onlyBoth' : 'staging.list.same')
}
</script>

<template>
  <PanelSection v-if="data && !copies.length">
    <UEmpty
      icon="i-cg-staging"
      :title="t('staging.list.none')"
      :description="t('staging.list.noneHint')"
      :actions="canManage ? [{ label: t('staging.list.new'), icon: 'i-cg-copy', color: 'primary', variant: 'solid', onClick: create }] : []"
    />
  </PanelSection>
  <PanelSection v-else :title="t('staging.list.title')" :description="t('staging.list.hint', { domain: site.domain })" icon="i-cg-staging" flush>
    <template #actions>
      <span v-if="data" class="text-[13px] text-muted">{{ t('staging.list.count', { n: copies.length, max: data.max }) }}</span>
      <UButton v-if="canManage" icon="i-cg-copy" :label="t('staging.list.new')" :disabled="!data || full" @click="create" />
    </template>
    <UAlert v-if="error && !data" color="error" variant="subtle" icon="i-cg-alert-circle" :title="error" class="m-4" />
    <USkeleton v-else-if="!data" class="m-4 h-24" />
    <ul v-else class="m-0 list-none divide-y divide-default p-0">
      <li v-for="c in copies" :key="c.id" class="relative grid gap-x-6 gap-y-1.5 px-4 py-3.5 transition-colors hover:bg-muted sm:px-5 md:grid-cols-[minmax(0,1.4fr)_minmax(0,1.2fr)_9rem] md:items-center">
        <div class="min-w-0">
          <NuxtLink :to="`/sites/${site.id}/staging/${c.id}`" class="text-[15px] font-semibold text-highlighted decoration-1 underline-offset-[0.2em] after:absolute after:inset-0 hover:text-cg-blue hover:underline">
            {{ c.name }}
          </NuxtLink>
          <p class="mono m-0 text-[13px] break-all text-muted">
            {{ c.domain }}
          </p>
        </div>
        <div class="min-w-0 text-sm">
          <UBadge v-if="c.busy" color="info" variant="subtle" :label="busyText(c)" />
          <UBadge v-else-if="c.status !== 'active'" color="error" variant="subtle" :label="t(`site.status.${c.status}`)" />
          <template v-else>
            <p class="m-0 text-default">
              {{ changes(c) }}
            </p>
            <UBadge v-if="c.changes?.both" color="warning" variant="subtle" size="sm" :label="t('staging.list.both', { n: c.changes.both }, c.changes.both)" />
          </template>
        </div>
        <p class="m-0 text-[13px] text-muted md:text-end">
          {{ t('staging.list.synced', { ago: fmtAgo(c.synced_at, locale) }) }}<br class="hidden md:inline"><span class="md:hidden"> · </span>{{ c.disk_bytes >= 0 ? fmtBytes(c.disk_bytes, locale) : '—' }}
        </p>
      </li>
    </ul>
    <p v-if="full" class="m-0 border-t border-default px-4 py-2.5 text-[13px] text-muted sm:px-5">
      {{ t('staging.list.full', { max: data!.max }) }}
    </p>
  </PanelSection>
</template>
