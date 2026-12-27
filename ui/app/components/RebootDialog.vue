<script setup lang="ts">
/**
 * Waits for the server to restart (issue 252). The boot ID tells a restart
 * from a server that only stopped answering: the wait ends when the status
 * carries another one, and then when the services are up.
 */
import type { ServiceInfo, SystemStatus } from '~/types'

const props = defineProps<{ bootId: string }>()
const emit = defineEmits<{ close: [boolean] }>()
const { t } = useI18n()
const api = useApi()

const POLL_MS = 3000
// A server that is down does not refuse a connection, it leaves it hanging.
const ANSWER_MS = 5000
// The panel stops answering well within this once a shutdown begins.
const STUCK_MS = 2 * 60_000
const SLOW_MS = 5 * 60_000
const SERVICES_MS = 90_000

type Phase = 'stopping' | 'down' | 'starting' | 'done' | 'stuck' | 'slow'
const phase = ref<Phase>('stopping')
const notRunning = ref<string[]>([])
const waiting = computed(() => phase.value === 'stopping' || phase.value === 'down' || phase.value === 'starting')
const asked = Date.now()
let backAt = 0
let timer: ReturnType<typeof setTimeout> | undefined
let gone = false

const get = <T>(path: string) => api.get<T>(path, { background: true, signal: AbortSignal.timeout(ANSWER_MS) })
const label = (s: ServiceInfo) => s.name === 'site-php' ? t('services.sitePhp') : s.name

async function poll() {
  try {
    if (!backAt) {
      const status = await get<SystemStatus>('/api/system/status')
      if (status.boot_id && status.boot_id !== props.bootId) {
        backAt = Date.now()
        phase.value = 'starting'
      } else if (Date.now() - asked > STUCK_MS) {
        phase.value = 'stuck'
      }
    }
    if (backAt) {
      const services = await get<ServiceInfo[]>('/api/services')
      notRunning.value = services.filter(s => s.state === 'failed' || s.state === 'stopped').map(label)
      if (!notRunning.value.length || Date.now() - backAt > SERVICES_MS) phase.value = 'done'
    }
  } catch (e) {
    // The session ended: the sign-in page is already on its way.
    if (isApiError(e) && e.status === 401) {
      emit('close', false)
      return
    }
    if (!backAt) phase.value = Date.now() - asked > SLOW_MS ? 'slow' : 'down'
  }
  if (!gone && phase.value !== 'done') timer = setTimeout(() => void poll(), POLL_MS)
}
timer = setTimeout(() => void poll(), POLL_MS)
onBeforeUnmount(() => {
  gone = true
  clearTimeout(timer)
})

const hint = computed(() => {
  if (phase.value === 'done') return notRunning.value.length ? t('reboot.notRunning', { list: notRunning.value.join(', ') }) : t('reboot.doneHint')
  return t(`reboot.${phase.value}Hint`)
})
const icon = computed(() => waiting.value
  ? { name: 'i-cg-refresh', class: 'animate-spin text-muted motion-reduce:animate-none' }
  : phase.value === 'done' && !notRunning.value.length
    ? { name: 'i-cg-check-circle', class: 'text-success' }
    : { name: 'i-cg-alert-circle', class: 'text-warning' })
</script>

<template>
  <UModal :title="t('reboot.title')" :close="false" :dismissible="false">
    <template #body>
      <div class="flex items-start gap-3" role="status">
        <UIcon :name="icon.name" class="mt-0.5 size-5 shrink-0" :class="icon.class" aria-hidden="true" />
        <div class="min-w-0">
          <p class="m-0 font-semibold text-highlighted">
            {{ t(`reboot.${phase}`) }}
          </p>
          <p class="mt-1 mb-0 text-sm text-pretty text-muted">
            {{ hint }}
          </p>
        </div>
      </div>
    </template>
    <template v-if="!waiting" #footer>
      <div class="flex w-full justify-end">
        <UButton color="neutral" variant="outline" :label="t('reboot.close')" @click="emit('close', phase === 'done')" />
      </div>
    </template>
  </UModal>
</template>
