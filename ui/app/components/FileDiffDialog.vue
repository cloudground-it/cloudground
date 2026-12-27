<script setup lang="ts">
/** One file as it is in production and in a staging copy, line by line. */
const props = defineProps<{ production: number, copy: number, path: string }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const api = useApi()

interface Read { content: string, binary: boolean, too_large: boolean }
const lines = ref<(DiffLine | null)[] | null>(null)
const problem = ref('')
const read = (site: number) => api.get<Read>(`/api/sites/${site}/files/read?path=${encodeURIComponent(`current/${props.path}`)}`)
  .catch((e) => {
    // A file that is new on one side is compared with an empty one.
    if (isApiError(e) && e.status === 404) return { content: '', binary: false, too_large: false }
    throw e
  })
onMounted(async () => {
  try {
    const [a, b] = await Promise.all([read(props.production), read(props.copy)])
    const d = a.binary || b.binary || a.too_large || b.too_large ? null : lineDiff(a.content, b.content)
    if (!d) problem.value = t('staging.diff.cannot')
    else if (!d.some(l => l.kind !== 'same')) problem.value = t('staging.diff.same')
    else lines.value = diffHunks(d)
  } catch (e) {
    problem.value = errorMessage(e)
  }
})
const sign = { same: ' ', added: '+', removed: '−' }
const tone = { same: '', added: 'bg-cg-ok-tint text-cg-ok', removed: 'bg-cg-err-tint text-cg-err' }
</script>

<template>
  <UModal :title="path.split('/').pop()" :description="path" :ui="{ content: 'sm:max-w-4xl', description: 'mono text-xs break-all', body: 'p-0 sm:p-0' }" @update:open="v => { if (!v) emit('close') }">
    <template #body>
      <p class="m-0 border-b border-default px-4 py-2 text-[13px] text-muted sm:px-6">
        {{ t('staging.diff.legend') }}
      </p>
      <p v-if="problem" class="m-0 p-4 text-sm text-muted sm:px-6">
        {{ problem }}
      </p>
      <USkeleton v-else-if="!lines" class="m-4 h-40" />
      <div v-else class="overflow-x-auto">
        <table class="mono w-full border-collapse text-xs leading-5">
          <tbody>
            <tr v-for="(l, i) in lines" :key="i" :class="l ? tone[l.kind] : 'text-muted'">
              <template v-if="l">
                <td class="w-px px-2 text-end text-dimmed select-none">
                  {{ l.a }}
                </td>
                <td class="w-px px-2 text-end text-dimmed select-none">
                  {{ l.b }}
                </td>
                <td class="w-px px-1 select-none" aria-hidden="true">
                  {{ sign[l.kind] }}
                </td>
                <td class="pe-4 whitespace-pre">
                  <span v-if="l.kind !== 'same'" class="sr-only">{{ t(`staging.kind.${l.kind === 'added' ? 'added' : 'removed'}`) }}: </span>{{ l.text }}
                </td>
              </template>
              <td v-else colspan="4" class="border-y border-default bg-muted px-4 text-center select-none">
                ⋯
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </UModal>
</template>
