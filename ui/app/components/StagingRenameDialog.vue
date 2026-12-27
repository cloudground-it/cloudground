<script setup lang="ts">
/** A copy's name, not its address. */
const props = defineProps<{ url: string, name: string }>()
const emit = defineEmits<{ close: [boolean] }>()
const { t } = useI18n()
const api = useApi()
const { busy, run } = useAction()
const value = ref(props.name)
async function save() {
  const name = value.value.trim()
  if (name && await run(() => api.patch(props.url, { name }), t('common.saved'))) emit('close', true)
}
</script>

<template>
  <UModal :title="t('staging.page.rename')" :description="t('staging.page.renameHint')" :close="false">
    <template #body>
      <UFormField :label="t('staging.create.name')">
        <UInput v-model="value" class="w-full" maxlength="60" autofocus @keydown.enter="save" />
      </UFormField>
    </template>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <UButton color="neutral" variant="ghost" :label="t('common.cancel')" @click="emit('close', false)" />
        <UButton color="primary" variant="solid" :label="t('common.save')" :disabled="!value.trim()" :loading="busy" @click="save" />
      </div>
    </template>
  </UModal>
</template>
