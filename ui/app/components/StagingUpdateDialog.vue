<script setup lang="ts">
/** Bringing production's current state into a copy, keeping its work or not. */
import type { Site, StagingCompare, StagingCopy } from '~/types'

const props = defineProps<{ site: Site, copy: StagingCopy, compare: StagingCompare | null }>()
const emit = defineEmits<{ close: [boolean] }>()
const { t } = useI18n()
const api = useApi()
const { busy, run } = useAction()

const based = computed(() => !!props.compare?.baseline_at)
const mode = ref<'keep' | 'fresh'>(based.value ? 'keep' : 'fresh')
const database = ref(false)
const typed = ref('')
const items = computed(() => (['keep', 'fresh'] as const).map(v => ({
  value: v,
  label: t(`staging.update.mode.${v}`),
  description: v === 'keep' && !based.value ? t('staging.update.keepNoBase') : t(`staging.update.modeHint.${v}`),
  disabled: v === 'keep' && !based.value
})))
const hasDatabase = computed(() => props.site.config.database.enabled)
const loses = computed(() => mode.value === 'fresh' || database.value)
const ready = computed(() => mode.value === 'keep' || typed.value.trim() === props.copy.domain)

async function update() {
  if (!ready.value || busy.value) return
  const body = { mode: mode.value, database: mode.value === 'fresh' || database.value, ...(mode.value === 'fresh' ? { confirm: props.copy.domain } : {}) }
  if (await run(() => api.post(`/api/sites/${props.site.id}/stagings/${props.copy.id}/update`, body), t('staging.update.started'))) emit('close', true)
}
</script>

<template>
  <UModal :title="t('staging.update.title', { copy: copy.name })" :description="t('staging.update.hint')" :close="false" :dismissible="false">
    <template #body>
      <div class="flex flex-col gap-4">
        <URadioGroup v-model="mode" :items="items" variant="card" :aria-label="t('staging.update.title', { copy: copy.name })" />
        <UCheckbox v-if="hasDatabase && mode === 'keep'" v-model="database" :label="t('staging.update.database')" :description="t('staging.update.databaseHint')" />
        <UAlert v-if="loses" color="warning" variant="subtle" icon="i-cg-alert-triangle" :description="mode === 'fresh' ? t('staging.update.losesAll') : t('staging.update.losesDatabase')" />
        <UFormField v-if="mode === 'fresh'" :label="t('confirm.typeToContinue', { text: copy.domain })">
          <UInput v-model="typed" class="w-full font-mono" :placeholder="copy.domain" @keydown.enter="update" />
        </UFormField>
      </div>
    </template>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <UButton color="neutral" variant="ghost" :label="t('common.cancel')" @click="emit('close', false)" />
        <UButton color="primary" variant="solid" icon="i-cg-sync" :label="t('staging.update.action')" :disabled="!ready" :loading="busy" @click="update" />
      </div>
    </template>
  </UModal>
</template>
