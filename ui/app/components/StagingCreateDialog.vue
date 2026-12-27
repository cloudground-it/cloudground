<script setup lang="ts">
/**
 * A new staging copy: a name and the address made from it. It says before
 * the clone starts whether the address already points here and whether the
 * disk has room; neither stops it.
 */
import type { Site, SystemStatus } from '~/types'

const props = defineProps<{ site: Site, first: boolean, taken: string[] }>()
const emit = defineEmits<{ close: [boolean] }>()
const { t, locale } = useI18n()
const api = useApi()
const { busy, run } = useAction()

const name = ref(props.first ? 'Staging' : '')
const label = ref('')
const edited = ref(false)
watch(name, (v) => { if (!edited.value) label.value = props.first && stagingSlug(v) === 'staging' ? '' : stagingSlug(v) }, { immediate: true })
const domain = computed(() => stagingDomain(label.value, props.site.domain))
const labelError = computed(() => {
  if (label.value !== stagingSlug(label.value)) return t('staging.create.addressBad')
  if (!label.value && !props.first) return edited.value ? t('staging.create.addressEmpty') : undefined
  return props.taken.includes(domain.value) ? t('staging.create.addressTaken') : undefined
})
const ready = computed(() => !!name.value.trim() && !labelError.value && (!!label.value || props.first))

const dns = ref('')
const askDNS = useDebounceFn(async (d: string) => {
  try {
    const r = await api.get<{ status: string }>(`/api/sites/dns-check?domain=${encodeURIComponent(d)}`)
    if (d === domain.value) dns.value = r.status
  } catch {
    if (d === domain.value) dns.value = 'unknown'
  }
}, 600)
watch(domain, (d) => {
  dns.value = ''
  if (ready.value) void askDNS(d)
}, { immediate: true })
const dnsLine = computed(() => {
  if (dns.value === 'here') return { icon: 'i-cg-check-circle', tone: 'text-cg-ok', text: t('staging.create.dnsHere') }
  if (['elsewhere', 'unresolved', 'partial'].includes(dns.value)) return { icon: 'i-cg-alert-triangle', tone: 'text-cg-warn', text: t('staging.create.dnsMissing') }
  return null
})

const size = ref<number | null>(null)
const free = ref<number | null>(null)
onMounted(async () => {
  const [u, s] = await Promise.all([
    api.get<{ latest?: { disk_bytes: number } }>(`/api/sites/${props.site.id}/usage?range=24h`).catch(() => null),
    api.get<SystemStatus>('/api/system/status').catch(() => null)
  ])
  size.value = u?.latest && u.latest.disk_bytes > 0 ? u.latest.disk_bytes : null
  free.value = s ? s.disk_free_mb * 1024 * 1024 : null
})
const tight = computed(() => size.value !== null && free.value !== null && size.value * 1.2 > free.value)

async function create() {
  if (!ready.value || busy.value) return
  if (await run(() => api.post(`/api/sites/${props.site.id}/stagings`, { name: name.value.trim(), label: label.value }), t('staging.create.started'))) emit('close', true)
}
</script>

<template>
  <UModal :title="t('staging.create.title')" :description="t('staging.create.hint', { domain: site.domain })" :close="false">
    <template #body>
      <form id="staging-create" class="flex flex-col gap-4" @submit.prevent="create">
        <UFormField :label="t('staging.create.name')" :help="t('staging.create.nameHelp')" required>
          <UInput v-model="name" class="w-full" maxlength="60" autofocus :placeholder="t('staging.create.namePlaceholder')" />
        </UFormField>
        <UFormField :label="t('staging.create.address')" :error="labelError">
          <UFieldGroup class="w-full">
            <UBadge color="neutral" variant="outline" class="mono shrink-0 text-[13px]" :label="label || !first ? 'staging-' : 'staging'" />
            <UInput v-model="label" class="min-w-0 flex-1 font-mono" maxlength="30" :aria-label="t('staging.create.address')" @update:model-value="edited = true" />
          </UFieldGroup>
          <p class="mono mt-1.5 mb-0 text-[13px] break-all text-muted">
            {{ domain }}
          </p>
        </UFormField>
        <ul class="m-0 flex list-none flex-col gap-1.5 p-0 text-[13px] text-muted">
          <li v-if="dnsLine" class="flex items-start gap-2">
            <UIcon :name="dnsLine.icon" class="mt-0.5 size-4 shrink-0" :class="dnsLine.tone" aria-hidden="true" />{{ dnsLine.text }}
          </li>
          <li v-if="size !== null && free !== null" class="flex items-start gap-2">
            <UIcon :name="tight ? 'i-cg-alert-triangle' : 'i-cg-disk'" class="mt-0.5 size-4 shrink-0" :class="tight ? 'text-cg-warn' : ''" aria-hidden="true" />{{ t('staging.create.space', { size: fmtBytes(size, locale), free: fmtBytes(free, locale) }) }}
          </li>
          <li class="flex items-start gap-2">
            <UIcon name="i-cg-lock" class="mt-0.5 size-4 shrink-0" aria-hidden="true" />{{ t('staging.create.private') }}
          </li>
        </ul>
      </form>
    </template>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <UButton color="neutral" variant="ghost" :label="t('common.cancel')" @click="emit('close', false)" />
        <UButton type="submit" form="staging-create" color="primary" variant="solid" :label="t('staging.create.action')" :disabled="!ready" :loading="busy" />
      </div>
    </template>
  </UModal>
</template>
