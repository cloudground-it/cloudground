import RebootDialog from '~/components/RebootDialog.vue'
import type { SystemStatus } from '~/types'

/**
 * Asks for a reboot of the server and waits for it to come back; resolves
 * true once it has. The operator types the server's address: a reboot takes
 * every site down.
 */
export function useReboot() {
  const { t } = useI18n()
  const api = useApi()
  const toast = useToast()
  const confirm = useConfirm()
  const dialog = useOverlay().create(RebootDialog)
  const busy = ref(false)

  async function reboot(): Promise<boolean> {
    const ok = await confirm({
      title: t('reboot.confirmTitle'),
      description: t('reboot.confirmHint'),
      danger: true,
      typed: window.location.hostname,
      confirmLabel: t('reboot.action')
    })
    if (!ok) return false
    busy.value = true
    // Read first: the answer to the reboot can be lost to the reboot.
    let bootId = ''
    try {
      bootId = (await api.get<SystemStatus>('/api/system/status')).boot_id ?? ''
      await api.post('/api/system/reboot')
    } catch (e) {
      // An answer that is not the panel's (none, or nginx's own error page)
      // after the request went out: the server is on its way down.
      const lost = isApiError(e) && !e.data && (e.status === 0 || e.status >= 502)
      if (!bootId || !lost) {
        const task = isApiError(e) && typeof e.data?.task_name === 'string' ? e.data.task_name : ''
        const why = errorMessage(e)
        toast.add({ title: t('reboot.refused'), description: task ? t('reboot.heldBy', { task }) : why.charAt(0).toUpperCase() + why.slice(1), color: 'error', icon: 'i-cg-alert-circle' })
        return false
      }
    } finally {
      busy.value = false
    }
    return await dialog.open({ bootId }) === true
  }

  return { busy, reboot }
}
