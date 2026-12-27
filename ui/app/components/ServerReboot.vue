<script setup lang="ts">
/**
 * Rebooting the server, now (issue 252) or at a time chosen for it (issue
 * 253), whether or not an update asks for it. One reboot can be planned.
 */
import type { RebootPlan } from '~/types'

defineProps<{ busy?: boolean }>()
const emit = defineEmits<{ reboot: [] }>()
const { t, locale } = useI18n()
const api = useApi()
const confirm = useConfirm()
const { busy: saving, run } = useAction()
// No event says that a planned reboot has begun to wait.
const { data, refresh } = useLive(() => api.get<RebootPlan>('/api/system/reboot'), { on: { types: ['alert.raised', 'alert.cleared'] }, fallbackMs: 60000, safetyMs: 60000 })
const planned = computed(() => data.value?.planned ?? null)

/** A date as a datetime-local input wants it: the browser's own time. */
function local(d: Date): string {
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
function nextNight(): Date {
  const d = new Date()
  if (d.getHours() >= 3) d.setDate(d.getDate() + 1)
  d.setHours(3, 0, 0, 0)
  return d
}
const at = ref(local(nextNight()))
const min = local(new Date())
const max = local(new Date(Date.now() + 30 * 86400000))
const time = computed(() => new Date(at.value))
const valid = computed(() => !Number.isNaN(time.value.getTime()) && time.value.getTime() > Date.now())

async function plan() {
  const when = fmtMoment(time.value.toISOString(), locale.value)
  const ok = await confirm({ title: t('reboot.planTitle', { when }), description: t('reboot.planConfirm'), danger: true, confirmLabel: t('reboot.plan') })
  if (ok && await run(() => api.put('/api/system/reboot/plan', { at: time.value.toISOString() }), t('reboot.planDone'))) await refresh()
}
async function cancel() {
  if (await run(() => api.del('/api/system/reboot/plan'), t('reboot.cancelled'))) await refresh()
}
defineExpose({ refresh })
</script>

<template>
  <PanelSection id="reboot" :title="t('reboot.title')" :description="t('reboot.hint')">
    <div v-if="planned" class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <div class="min-w-0">
        <p class="m-0 text-sm font-semibold text-highlighted">
          {{ t('reboot.plannedFor', { when: fmtMoment(planned.at, locale) }) }}
        </p>
        <p class="mt-0.5 mb-0 text-[13px] text-pretty text-muted">
          {{ planned.waiting_for ? t('reboot.waitingFor', { what: planned.waiting_for }) : t('reboot.plannedBy', { who: planned.by }) }}
        </p>
      </div>
      <UButton color="neutral" variant="outline" icon="i-cg-x" :label="t('reboot.cancel')" :loading="saving" @click="cancel" />
    </div>
    <UFormField v-else :label="t('reboot.planLabel')" :help="t('reboot.planHelp')" class="max-w-2xl">
      <UFieldGroup>
        <UInput v-model="at" type="datetime-local" :min="min" :max="max" class="font-mono" />
        <UButton color="neutral" variant="outline" icon="i-cg-clock" :label="t('reboot.plan')" :disabled="!valid" :loading="saving" @click="plan" />
      </UFieldGroup>
    </UFormField>
    <template #footer>
      <UButton color="error" variant="outline" icon="i-cg-power" :label="t('reboot.now')" :loading="busy" @click="emit('reboot')" />
    </template>
  </PanelSection>
</template>
