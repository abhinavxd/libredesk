import { ref, computed, watch } from 'vue'
import { defineStore } from 'pinia'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS } from '@/constants/emitterEvents'
import { useUserStore } from '@/stores/user'
import api from '@/api'
import { MACRO_CONTEXT } from '@main/constants/conversation'
import { useCommandPalette } from '@main/features/command/useCommandPalette'
import { permissions as perms } from '@/constants/permissions.js'

export const useMacroStore = defineStore('macroStore', () => {
    const searchResults = ref([])
    const searchLoading = ref(false)
    // Per-macro message content, fetched on demand (the search response carries none).
    const macroContents = ref({})
    let contentFetches = {}
    const emitter = useEmitter()
    const userStore = useUserStore()
    const replyView = ref('')
    const palette = useCommandPalette()
    const currentView = computed(() =>
        palette.macroContext.value === MACRO_CONTEXT.NEW_CONVERSATION
            ? 'starting_conversation'
            : replyView.value
    )
    let searchSeq = 0

    // Results of one view must not be offered in another, such as note macros in a reply.
    watch(currentView, () => {
        searchSeq++
        searchLoading.value = false
        searchResults.value = []
    }, { flush: 'sync' })

    // actionPermissions is a map of action names to their corresponding permissions that a user must have to perform the action.
    const actionPermissions = {
        assign_team: perms.CONVERSATIONS_UPDATE_TEAM_ASSIGNEE,
        assign_user: perms.CONVERSATIONS_UPDATE_USER_ASSIGNEE,
        set_status: perms.CONVERSATIONS_UPDATE_STATUS,
        set_priority: perms.CONVERSATIONS_UPDATE_PRIORITY,
        send_private_note: perms.MESSAGES_WRITE_PRIVATE,
        send_reply: perms.MESSAGES_WRITE,
        add_tags: perms.CONVERSATIONS_UPDATE_TAGS,
        set_tags: perms.CONVERSATIONS_UPDATE_TAGS,
        remove_tags: perms.CONVERSATIONS_UPDATE_TAGS,
    }

    const macroOptions = computed(() => {
        let filtered = searchResults.value.map(macro => ({
            ...macro,
            actions: macro.actions.filter(action => {
                const permission = actionPermissions[action.type]
                if (!permission) return true
                return userStore.can(permission)
            })
        }))

        // Skip macros that do not have any actions left AND no message content.
        filtered = filtered.filter(macro => !(macro.actions.length === 0 && !macro.has_message_content))

        return filtered.map(macro => ({
            ...macro,
            label: macro.name,
            value: String(macro.id),
        }))
    })

    const searchMacros = async (query = '') => {
        const seq = ++searchSeq
        searchLoading.value = true
        try {
            const params = { view: currentView.value }
            if (query.trim()) params.q = query.trim()
            const response = await api.searchMacros(params)
            if (seq !== searchSeq) return
            searchResults.value = response?.data?.data || []
        } catch (error) {
            if (seq !== searchSeq) return
            emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
                variant: 'destructive',
                description: handleHTTPError(error).message
            })
        } finally {
            if (seq === searchSeq) searchLoading.value = false
        }
    }

    const fetchMacroContent = (id) => {
        if (id in macroContents.value) return Promise.resolve(macroContents.value[id])
        const fetches = contentFetches
        if (!fetches[id]) {
            fetches[id] = api.getMacro(id)
                .then(response => {
                    const content = response?.data?.data?.message_content || ''
                    if (fetches === contentFetches) macroContents.value[id] = content
                    return content
                })
                .finally(() => {
                    delete fetches[id]
                })
        }
        return fetches[id]
    }

    const clearCache = () => {
        searchSeq++
        searchLoading.value = false
        searchResults.value = []
        macroContents.value = {}
        contentFetches = {}
    }

    const setCurrentView = (view) => {
        replyView.value = view
    }

    return {
        searchResults,
        searchLoading,
        macroOptions,
        macroContents,
        currentView,
        searchMacros,
        fetchMacroContent,
        clearCache,
        setCurrentView
    }
})
