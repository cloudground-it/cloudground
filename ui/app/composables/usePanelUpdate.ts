import UpdateDialog from '~/components/UpdateDialog.vue'
import type { UpdateStatus } from '~/types'

/**
 * The panel's own update (issue 257): what is running, whether there is a
 * newer release, asking again, and installing it. The Dashboard and the
 * settings share it, so both ask the same question and wait the same way.
 */
export function usePanelUpdate() {
  const { t } = useI18n()
  const api = useApi()
  const toast = useToast()
  const confirm = useConfirm()
  const dialog = useOverlay().create(UpdateDialog)
  const { data: status, refresh } = useLoad(() => api.get<UpdateStatus>('/api/system/update'))
  const checking = ref(false)
  const starting = ref(false)

  /** Asks the release feed now, also when the check at opening is off. */
  async function check() {
    checking.value = true
    try {
      status.value = await api.get<UpdateStatus>('/api/system/update?refresh=1')
    } catch (e) {
      toast.add({ title: t('common.failed'), description: errorMessage(e), color: 'error', icon: 'i-cg-alert-circle' })
    } finally {
      checking.value = false
    }
  }

  async function install() {
    const version = status.value?.latest
    if (!version || !status.value?.update_available) return
    if (!await confirm({ title: t('panelUpdate.confirmTitle', { version }), description: t('panelUpdate.confirmHint'), confirmLabel: t('dashboard.updateNow') })) return
    starting.value = true
    try {
      await api.post('/api/panel/update', { version })
    } catch (e) {
      const task = isApiError(e) && typeof e.data?.task_name === 'string' ? e.data.task_name : ''
      toast.add({ title: t('panelUpdate.refused'), description: task ? t('panelUpdate.heldBy', { task }) : errorMessage(e), color: 'error', icon: 'i-cg-alert-circle' })
      return
    } finally {
      starting.value = false
    }
    await dialog.open({ version })
    await refresh()
  }

  return { status, checking, starting, check, install }
}
