<script setup lang="ts">
/**
 * Follows a panel update until the new version answers (issue 257). The
 * services restart under this page; a release that does not come up healthy
 * is rolled back by the server, and then the old version answers again.
 */
import type { UpdateStatus } from '~/types'

const props = defineProps<{ version: string }>()
const emit = defineEmits<{ close: [boolean] }>()
const { t } = useI18n()
const api = useApi()

const POLL_MS = 2000
const ANSWER_MS = 5000
// The guard waits up to 2 minutes for the agent and 60 s for a healthy
// panel, and a rollback starts the old release again after that.
const FAILED_MS = 5 * 60_000

const phase = ref<'updating' | 'done' | 'failed'>('updating')
const running = ref('')
const asked = Date.now()
let timer: ReturnType<typeof setTimeout> | undefined
let gone = false

async function poll() {
  try {
    const s = await api.get<UpdateStatus>('/api/system/update', { background: true, signal: AbortSignal.timeout(ANSWER_MS) })
    running.value = s.current
    if (s.current === props.version) phase.value = 'done'
  } catch (e) {
    if (isApiError(e) && e.status === 401) {
      emit('close', false)
      return
    }
  }
  if (phase.value === 'updating' && Date.now() - asked > FAILED_MS) phase.value = 'failed'
  if (!gone && phase.value === 'updating') timer = setTimeout(() => void poll(), POLL_MS)
}
timer = setTimeout(() => void poll(), POLL_MS)
onBeforeUnmount(() => {
  gone = true
  clearTimeout(timer)
})

const icon = computed(() => ({
  updating: { name: 'i-cg-refresh', class: 'animate-spin text-muted motion-reduce:animate-none' },
  done: { name: 'i-cg-check-circle', class: 'text-success' },
  failed: { name: 'i-cg-alert-circle', class: 'text-warning' }
})[phase.value])

// The page is the old version's: its scripts are gone from the server.
function reload() {
  window.location.reload()
}
</script>

<template>
  <UModal :title="t('panelUpdate.title')" :close="false" :dismissible="false">
    <template #body>
      <div class="flex items-start gap-3" role="status">
        <UIcon :name="icon.name" class="mt-0.5 size-5 shrink-0" :class="icon.class" aria-hidden="true" />
        <div class="min-w-0">
          <p class="m-0 font-semibold text-highlighted">
            {{ t(`panelUpdate.${phase}`, { version }) }}
          </p>
          <p class="mt-1 mb-0 text-sm text-pretty text-muted">
            {{ phase === 'failed' && !running ? t('panelUpdate.silentHint') : t(`panelUpdate.${phase}Hint`, { version: running }) }}
          </p>
        </div>
      </div>
    </template>
    <template v-if="phase !== 'updating'" #footer>
      <div class="flex w-full justify-end gap-2">
        <UButton v-if="phase === 'failed'" color="neutral" variant="outline" :label="t('reboot.close')" @click="emit('close', false)" />
        <UButton v-else variant="solid" color="primary" icon="i-cg-refresh" :label="t('panelUpdate.reload')" @click="reload" />
      </div>
    </template>
  </UModal>
</template>
