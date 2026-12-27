import { useRouter } from 'vue-router'
import { useIsMobile } from '@shared-ui/composables'
import { useConversationStore } from '@main/stores/conversation'

export function useInboxNavigation() {
  const router = useRouter()
  const isMobile = useIsMobile()
  const conversationStore = useConversationStore()

  const lastConversationUUID = () => isMobile.value ? null : conversationStore.current?.uuid

  const navigate = (listName, params) => {
    const uuid = lastConversationUUID()
    if (uuid) {
      return router.push({ name: `${listName}-conversation`, params: { ...params, uuid } })
    }
    return router.push({ name: listName, params })
  }

  const navigateToInbox = (type) => navigate('inbox', { type })
  const navigateToTeamInbox = (teamID) => navigate('team-inbox', { teamID })
  const navigateToViewInbox = (viewID) => navigate('view-inbox', { viewID })

  return { navigateToInbox, navigateToTeamInbox, navigateToViewInbox }
}
