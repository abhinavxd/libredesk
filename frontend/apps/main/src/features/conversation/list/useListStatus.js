import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { savedStatusID } from '@main/components/filter/filterTree'
import { useConversationStore } from '@main/stores/conversation'

// A view starts on the status it is saved with, and picking another never changes the view.
export function useListStatus() {
  const route = useRoute()
  const { t } = useI18n()
  const conversationStore = useConversationStore()

  // '' without a status rule, and null when the rule is not one plain status, which hides the filter.
  const viewStatusID = computed(() =>
    route.params.viewID ? savedStatusID(conversationStore.conversations.viewFilters) : ''
  )
  const canPickStatus = computed(() => viewStatusID.value !== null)

  const statusOptions = computed(() => [
    ...(viewStatusID.value === '' ? [{ label: t('globals.messages.all'), value: '' }] : []),
    ...conversationStore.statusOptions
  ])

  const statusID = computed(() => {
    const picked = conversationStore.getListStatus
    if (!picked) return viewStatusID.value
    return conversationStore.statusOptions.find((status) => status.label === picked)?.value
  })
  const statusLabel = computed(
    () =>
      conversationStore.getListStatus ||
      statusOptions.value.find((status) => status.value === viewStatusID.value)?.label
  )

  // True when chats of different statuses can sit next to each other.
  const mixesStatuses = computed(() => !conversationStore.getListStatus && !viewStatusID.value)

  const pickStatus = (status) => {
    if (status.value === statusID.value) return
    conversationStore.setListStatus(status.value === viewStatusID.value ? '' : status.label)
  }

  return { canPickStatus, statusOptions, statusID, statusLabel, mixesStatuses, pickStatus }
}
