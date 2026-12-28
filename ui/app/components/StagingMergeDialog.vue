<script setup lang="ts">
/**
 * The last look before a merge: what goes to production, what the check
 * measures, and what happens if something is wrong. A copy that is only
 * slower can be taken from the start: a finished site over an empty one
 * always is. Database tables replace production's, so they ask for its
 * address.
 */
import type { Site, StagingCompare, StagingCopy } from '~/types'

const props = defineProps<{ site: Site, copy: StagingCopy, compare: StagingCompare, plan: StagingPlan, tables: string[] }>()
const emit = defineEmits<{ close: [boolean] }>()
const { t, locale } = useI18n()
const api = useApi()
const { busy, run } = useAction()

const probePaths = ref('/')
const slower = ref(false)
const typed = ref('')
const paths = () => probePaths.value.split(/[\s,]+/).map(p => p.trim()).filter(Boolean)
const ready = computed(() => !props.tables.length || typed.value.trim() === props.site.domain)

const rows = computed(() => {
  const out = props.plan.items.map(it => ({
    key: it.id,
    name: stagingName(it.name, t),
    note: it.copy === 'removed'
      ? t('staging.review.willRemove')
      : it.side === 'both' ? t('staging.merge.replaces') : props.plan.left[it.id] ? t('staging.review.leftOut', { n: props.plan.left[it.id]!.length }, props.plan.left[it.id]!.length) : '',
    warn: it.copy === 'removed' || it.side === 'both'
  }))
  // First: it is what an undo can cost the most.
  if (props.tables.length) out.unshift({ key: 'db', name: t('staging.review.database'), note: props.tables.length > 12 ? t('staging.review.tables', { n: props.tables.length }, props.tables.length) : props.tables.join(', '), warn: true })
  return out
})

async function merge() {
  if (!ready.value || busy.value) return
  const body = {
    items: props.plan.items.map(it => ({ id: it.id, name: it.name, digest: it.digest, ...(props.plan.left[it.id] ? { leave: props.plan.left[it.id] } : {}) })),
    tables: props.tables,
    paths: paths(),
    accept_slower: slower.value,
    ...(props.tables.length ? { confirm: props.site.domain } : {})
  }
  if (await run(() => api.post(`/api/sites/${props.site.id}/stagings/${props.copy.id}/merge`, body), t('staging.merge.started'))) emit('close', true)
}
</script>

<template>
  <UModal :title="t('staging.merge.title', { domain: site.domain })" :description="t('staging.merge.hint', { copy: copy.name })" :close="false" :dismissible="false">
    <template #body>
      <div class="flex flex-col gap-4">
        <ul class="m-0 max-h-72 list-none divide-y divide-default overflow-y-auto border border-default p-0">
          <li v-for="r in rows" :key="r.key" class="flex flex-wrap items-baseline justify-between gap-x-4 px-3 py-2 text-sm">
            <span class="font-medium text-highlighted">{{ r.name }}</span>
            <span v-if="r.note" class="min-w-0 text-[13px] break-words" :class="r.warn ? 'text-cg-warn' : 'text-muted'">{{ r.note }}</span>
          </li>
        </ul>
        <ol class="m-0 flex list-none flex-col gap-2 p-0 text-[13px] text-pretty text-muted">
          <li class="flex items-start gap-2">
            <UIcon name="i-cg-gauge" class="mt-0.5 size-4 shrink-0" aria-hidden="true" />{{ t(slower ? 'staging.merge.measuresSlower' : 'staging.merge.measures') }}
          </li>
          <li class="flex items-start gap-2">
            <UIcon name="i-cg-snapshot" class="mt-0.5 size-4 shrink-0" aria-hidden="true" />{{ t('staging.merge.saves') }}
          </li>
          <li class="flex items-start gap-2">
            <UIcon name="i-cg-rollback" class="mt-0.5 size-4 shrink-0" aria-hidden="true" />{{ t('staging.merge.undoes') }}
          </li>
        </ol>
        <UFormField :label="t('staging.merge.pages')" :help="t('staging.merge.pagesHelp')">
          <UInput v-model="probePaths" class="w-full font-mono" placeholder="/ /shop/ /blog/" />
        </UFormField>
        <UCheckbox v-model="slower" :label="t('staging.merge.slower')" :description="t('staging.merge.slowerHint')" />
        <template v-if="tables.length">
          <UAlert color="warning" variant="subtle" icon="i-cg-alert-triangle" :description="compare.tables_at ? t('staging.merge.tables', { date: fmtMoment(compare.tables_at, locale) }) : t('staging.merge.tablesNoBase')" />
          <UFormField :label="t('confirm.typeToContinue', { text: site.domain })">
            <UInput v-model="typed" class="w-full font-mono" :placeholder="site.domain" @keydown.enter="merge" />
          </UFormField>
        </template>
      </div>
    </template>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <UButton color="neutral" variant="ghost" :label="t('common.cancel')" @click="emit('close', false)" />
        <UButton color="primary" variant="solid" icon="i-cg-git-merge" :label="t('staging.merge.action')" :disabled="!ready" :loading="busy" @click="merge" />
      </div>
    </template>
  </UModal>
</template>
