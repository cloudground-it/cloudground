<script setup lang="ts">
/**
 * One merge: its steps while it runs, then how it ended. A merge that the
 * check stopped can be tried again anyway; a finished one can be undone
 * until production changes again.
 */
import type { StagingMerge, StagingStage } from '~/types'

const props = defineProps<{ merge: StagingMerge, domain: string, canManage: boolean, busy: boolean }>()
const emit = defineEmits<{ undo: [], force: [], dismiss: [] }>()
const { t } = useI18n()

const icon: Record<StagingStage, string> = { save: 'i-cg-snapshot', measure: 'i-cg-gauge', files: 'i-cg-file-code', media: 'i-cg-image', database: 'i-cg-database', verify: 'i-cg-check-circle' }
const at = computed(() => props.merge.stage ? props.merge.stages.indexOf(props.merge.stage) : -1)
const stateOf = (i: number): 'done' | 'now' | 'next' | 'stopped' => {
  if (props.merge.status === 'done') return 'done'
  if (i < at.value) return 'done'
  if (i > at.value) return 'next'
  return props.merge.status === 'running' ? 'now' : 'stopped'
}
const word = { done: 'text-cg-ok', now: 'text-cg-blue', next: 'text-muted', stopped: 'text-cg-err' }
const report = ref(false)
const shown = (p: BlockedPage, n: number) => p.why === 'slower' ? `${fmtNumber(n)} ms` : String(n)
const blocked = computed(() => mergeBlocked(props.merge.guard))
/** Which words say how it stands: it may have failed before it touched production, or left it half merged. */
const said = computed(() => {
  const m = props.merge
  if (m.status === 'blocked') return blocked.value.kind
  if (m.status !== 'failed') return m.status
  return !m.restored ? 'half' : m.stage === 'measure' || m.stage === 'save' ? 'untouched' : 'failed'
})
</script>

<template>
  <PanelSection
    :title="t(`staging.status.${said === 'half' || said === 'untouched' ? 'failed' : said}`, { domain })"
    :description="t(`staging.status.${said}Hint`, { copy: merge.copy_name })"
    :icon="merge.status === 'done' ? 'i-cg-check-circle' : merge.status === 'running' || merge.status === 'undoing' ? 'i-cg-git-merge' : 'i-cg-alert-triangle'"
  >
    <template v-if="merge.guard" #actions>
      <UButton size="sm" color="neutral" variant="outline" :label="t('staging.status.report')" :trailing-icon="report ? 'i-cg-chevron-up' : 'i-cg-chevron-down'" :aria-expanded="report" @click="report = !report" />
    </template>
    <ol class="m-0 grid list-none gap-px border border-default bg-(--cg-rule) p-0 sm:auto-cols-fr sm:grid-flow-col" role="status">
      <li v-for="(s, i) in merge.stages" :key="s" class="flex items-center gap-2.5 bg-default px-3 py-2.5 sm:flex-col sm:items-start sm:gap-1.5">
        <UIcon :name="stateOf(i) === 'now' ? 'i-cg-loader' : stateOf(i) === 'done' ? 'i-cg-check' : stateOf(i) === 'stopped' ? 'i-cg-x' : icon[s]" class="size-[18px] shrink-0" :class="[word[stateOf(i)], stateOf(i) === 'now' ? 'animate-spin motion-reduce:animate-none' : '']" aria-hidden="true" />
        <span class="text-[13px]" :class="stateOf(i) === 'next' ? 'text-muted' : 'font-medium text-highlighted'">{{ t(`staging.stage.${s}`) }}<span class="sr-only">: {{ t(`staging.stageState.${stateOf(i)}`) }}</span></span>
      </li>
    </ol>
    <ul v-if="merge.status === 'blocked' && blocked.pages.length" class="m-0 flex list-none flex-col gap-1 p-0 text-sm text-pretty text-highlighted">
      <li v-for="p in blocked.pages" :key="p.path">
        {{ t(`staging.blocked.${p.why}`, { path: p.path, copy: shown(p, p.copy), production: shown(p, p.production) }) }}
      </li>
    </ul>
    <p v-if="merge.error" class="mono m-0 text-[13px] break-words text-cg-err">
      {{ merge.error }}
    </p>
    <GuardReport v-if="merge.guard && report" :report="merge.guard" />
    <template v-if="canManage && merge.status !== 'running' && merge.status !== 'undoing'" #footer>
      <UButton v-if="merge.undo === 'yes'" color="neutral" variant="outline" icon="i-cg-rollback" :label="t('staging.undo.action')" :loading="busy" @click="emit('undo')" />
      <UButton v-if="merge.status === 'blocked'" color="warning" variant="outline" icon="i-cg-git-merge" :label="t('staging.status.force')" :loading="busy" @click="emit('force')" />
      <UButton color="neutral" variant="ghost" :label="t('staging.status.dismiss')" @click="emit('dismiss')" />
    </template>
  </PanelSection>
</template>
