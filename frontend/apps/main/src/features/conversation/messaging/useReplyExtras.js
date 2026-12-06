import { reactive } from 'vue'

// What the next reply carries besides its text: a time to send it and WhatsApp buttons or a list.
// One reply box is open at a time, so the state is shared by the composer, its menu bar and the dialogs.
const state = reactive({
  scheduledAt: null,
  interactive: null,
  scheduleDialogOpen: false,
  interactiveDialogOpen: false
})

export function useReplyExtras () {
  const reset = () => {
    state.scheduledAt = null
    state.interactive = null
    state.scheduleDialogOpen = false
    state.interactiveDialogOpen = false
  }
  return { extras: state, reset }
}
