<script setup lang="ts">
/** Rebooting the server (issue 252), whether or not an update asks for it. */
defineProps<{ busy?: boolean }>()
const emit = defineEmits<{ reboot: [] }>()
const { t } = useI18n()
</script>

<template>
  <PanelSection id="reboot" :title="t('reboot.title')" :description="t('reboot.hint')">
    <template #footer>
      <UButton color="error" variant="outline" icon="i-cg-power" :label="t('reboot.action')" :loading="busy" @click="emit('reboot')" />
    </template>
  </PanelSection>
</template>
