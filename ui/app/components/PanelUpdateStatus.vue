<script setup lang="ts">
/** Which version runs and whether there is a newer one (issue 257). */
const { t, locale } = useI18n()
const { isAdmin } = useAuth()
const { status, checking, starting, check, install } = usePanelUpdate()

const title = computed(() => {
  const s = status.value
  if (!s) return ''
  if (s.update_available) return t('dashboard.updateAvailable', { version: s.latest })
  return s.latest && !s.error ? t('panelUpdate.newest', { version: s.current }) : t('panelUpdate.running', { version: s.current })
})
const hint = computed(() => {
  const s = status.value
  if (!s) return ''
  const parts: string[] = []
  if (s.update_available) parts.push(t('dashboard.updateRunning', { version: s.current }))
  // An origin that is not compiled in fails before any check is made.
  if (s.error) parts.push(t(s.checked_at ? 'panelUpdate.checkFailed' : 'panelUpdate.noOrigin'))
  else if (s.checked_at) parts.push(t('panelUpdate.checked', { ago: fmtAgo(s.checked_at, locale.value) }))
  else parts.push(t('panelUpdate.never'))
  return parts.join(' ')
})
const canCheck = computed(() => isAdmin.value && !(status.value?.error && !status.value.checked_at))
</script>

<template>
  <div v-if="status" class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 border-b border-default pb-4">
    <div class="flex min-w-0 items-start gap-2.5">
      <UIcon :name="status.update_available ? 'i-cg-download' : status.latest && !status.error ? 'i-cg-check-circle' : 'i-cg-alert-circle'" class="mt-0.5 size-[18px] shrink-0" :class="status.update_available ? 'text-cg-blue' : status.latest && !status.error ? 'text-success' : 'text-muted'" aria-hidden="true" />
      <div class="min-w-0">
        <p class="m-0 text-sm font-semibold text-highlighted">
          {{ title }}
        </p>
        <p class="mt-0.5 mb-0 text-[13px] text-pretty text-muted">
          {{ hint }}
        </p>
      </div>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <UButton v-if="canCheck" color="neutral" variant="outline" icon="i-cg-refresh" :label="t('panelUpdate.check')" :loading="checking" @click="check" />
      <UButton v-if="status.update_available && status.notes_url" color="neutral" variant="outline" :to="status.notes_url" target="_blank" :label="t('dashboard.whatsNew')" />
      <UButton v-if="isAdmin && status.update_available" variant="solid" color="primary" icon="i-cg-download" :label="t('dashboard.updateNow')" :loading="starting" @click="install" />
    </div>
  </div>
  <USkeleton v-else class="h-12" />
</template>
