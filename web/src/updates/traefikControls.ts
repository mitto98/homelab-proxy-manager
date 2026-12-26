import { computed, ref } from 'vue'
import { useCanWrite } from '@/composables/useCanWrite'
import { useTraefikUpdateQuery, useUpdatesQuery } from '@/updates/queries'
import { isRunning, outcomeText, progressText } from '@/updates/traefikProgress'

export type TraefikAction = 'update' | 'revert'

/**
 * What the banner and Settings share about updating Traefik from the Panel: the
 * progress, the outcome, which buttons an admin may press, and the dialog they open.
 */
export function useTraefikUpdateControls() {
  const state = useTraefikUpdateQuery()
  const updates = useUpdatesQuery()
  const canWrite = useCanWrite()

  // The last known state is kept through failed polls, so progress still shows while
  // Traefik restarts. Buttons need a state that loaded and whose last poll worked.
  const last = computed(() => state.data.value)
  const running = computed(() => isRunning(last.value?.phase))
  // Whether this installation updates Traefik itself; otherwise the notice says how by hand.
  const supported = computed(
    () => state.status.value === 'success' && last.value?.supported === true,
  )

  const actionable = computed(() => supported.value && canWrite.value && !running.value)

  const progress = computed(() => (last.value ? progressText(last.value) : ''))
  // The Panel remembers how the last run ended. That is old news once another Traefik
  // runs than the one it left, for example after an upgrade by hand.
  const stale = computed(() => {
    const current = updates.data.value?.traefik.current
    const s = last.value
    return !!current && !!s && current !== (s.phase === 'failed' ? s.from : s.to)
  })
  const outcome = computed(() => (last.value && !stale.value ? outcomeText(last.value) : ''))
  const failure = computed(() =>
    last.value?.phase === 'failed' && !stale.value ? last.value.error : '',
  )

  // The version the daily check offers, when an admin may install it now.
  const offer = computed(() => {
    const t = updates.data.value?.traefik
    return actionable.value && t?.updateAvailable ? t : undefined
  })
  const revertTo = computed(() => (actionable.value ? (last.value?.revertTo ?? '') : ''))

  const dialogOpen = ref(false)
  const dialogAction = ref<TraefikAction>('update')
  const dialog = ref({ from: '', to: '', notesUrl: '' })
  // Filled in when the dialog opens: what the admin confirms must not change under
  // it, and the offer is gone while the dialog closes.
  function ask(action: TraefikAction) {
    dialogAction.value = action
    if (action === 'update') {
      const t = offer.value
      dialog.value = { from: t?.current ?? '', to: t?.latest ?? '', notesUrl: t?.url ?? '' }
    } else {
      // After a failure Traefik is back on `from`; after a success it runs `to`.
      const s = last.value
      const from = (s?.phase === 'failed' ? s.from : s?.to) ?? ''
      dialog.value = { from, to: revertTo.value, notesUrl: '' }
    }
    dialogOpen.value = true
  }

  return {
    progress,
    outcome,
    failure,
    offer,
    revertTo,
    dialogOpen,
    dialogAction,
    dialog,
    ask,
    supported,
  }
}
