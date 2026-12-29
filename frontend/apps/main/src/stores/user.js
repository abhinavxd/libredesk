import { ref, computed, watch } from 'vue'
import { defineStore } from 'pinia'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents'
import { adminNavItems, reportsNavItems } from '@main/constants/navigation'
import { filterNavItems } from '@main/utils/nav-permissions'
import api from '@main/api'
import { useDebounceFn, useEventListener, useStorage } from '@vueuse/core'

export const useUserStore = defineStore('user', () => {
  const user = ref({
    id: null,
    first_name: '',
    last_name: '',
    avatar_url: '',
    email: '',
    teams: [],
    permissions: [],
    roles: [],
    availability_status: 'offline',
  })
  const emitter = useEmitter()

  const userID = computed(() => user.value.id)
  const firstName = computed(() => user.value.first_name || '')
  const lastName = computed(() => user.value.last_name || '')
  const avatar = computed(() => user.value.avatar_url || '')
  const permissions = computed(() => user.value.permissions || [])
  const roles = computed(() => user.value.roles || [])
  const email = computed(() => user.value.email)
  const teams = computed(() => user.value.teams || [])
  const undoSendSeconds = computed(() => user.value.preferences?.undo_send_seconds ?? 0)
  const listDisplay = computed(() => user.value.preferences?.conversation_list ?? {})

  const getFullName = computed(() => {
    const first = user.value.first_name ?? ''
    const last = user.value.last_name ?? ''
    if (!last) return first
    return `${first} ${last}`.trim()
  })

  const getInitials = computed(() => {
    const firstInitial = user.value.first_name?.charAt(0)?.toUpperCase() || ''
    const lastInitial = user.value.last_name?.charAt(0)?.toUpperCase() || ''
    return `${firstInitial}${lastInitial}`
  })

  const can = (permission) => {
    return user.value.permissions.includes(permission)
  }

  const hasAdminTabPermissions = computed(() => {
    return filterNavItems(adminNavItems, can).length > 0
  })

  const hasReportTabPermissions = computed(() => {
    return filterNavItems(reportsNavItems, can).length > 0
  })

  const getCurrentUser = async () => {
    try {
      const response = await api.getCurrentUser()
      const userData = response?.data?.data
      if (userData) {
        user.value = userData
      } else {
        throw new Error('No user data found')
      }
    } catch (error) {
      if (error.response?.status !== 401) {
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: handleHTTPError(error).message
        })
      }
    }
  }

  const setCurrentUser = (userData) => {
    user.value = userData
  }

  const setAvatar = (avatarURL) => {
    if (typeof avatarURL !== 'string') {
      console.warn('Avatar URL must be a string')
      return
    }
    user.value.avatar_url = avatarURL
  }

  const clearAvatar = () => {
    user.value.avatar_url = ''
  }

  // Set and watch user availability status in localStorage to sync across tabs
  const availabilityStatusStorage = useStorage('user_availability_status', user.value.availability_status)
  watch(availabilityStatusStorage, (newVal) => {
    user.value.availability_status = newVal
  })

  const updateUserAvailability = async (status, source = 'user') => {
    try {
      const apiStatus = status === 'away' && source === 'user' ? 'away_manual' : status
      const response = await api.updateCurrentUserAvailability({ status: apiStatus, source })
      const returnedStatus = response?.data?.data?.availability_status ?? apiStatus
      user.value.availability_status = returnedStatus
      availabilityStatusStorage.value = returnedStatus
    } catch (error) {
      if (error?.response?.status === 401) window.location.href = '/'
    }
  }

  const updatePreferences = async (changes) => {
    await api.updateCurrentUserPreferences(changes)
    user.value.preferences = { ...user.value.preferences, ...changes }
  }

  // Only the changed settings are sent, so this tab never replaces what another tab saved.
  const page = crypto.getRandomValues(new Uint32Array(1))[0]
  let revision = 0
  const lastWrite = {}
  let unsavedDisplay = {}
  const updateListDisplay = (changes) => {
    // Columns changed before the saved ones arrive would replace them.
    if (!userID.value) return
    user.value.preferences = {
      ...user.value.preferences,
      conversation_list: { ...listDisplay.value, ...changes }
    }
    unsavedDisplay = { ...unsavedDisplay, ...changes }
    saveListDisplaySoon()
  }
  const sendListDisplay = async () => {
    if (!Object.keys(unsavedDisplay).length) return
    const changes = unsavedDisplay
    unsavedDisplay = {}
    const write = { page, revision: ++revision }
    for (const key of Object.keys(changes)) lastWrite[key] = write
    try {
      await api.updateCurrentUserPreferences(
        { conversation_list: changes, list_write: write },
        { keepalive: true }
      )
    } catch (error) {
      // A failed request must never put an older edit back into the next save.
      for (const [key, value] of Object.entries(changes)) {
        if (lastWrite[key] === write && !(key in unsavedDisplay)) unsavedDisplay[key] = value
      }
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        variant: 'destructive',
        description: handleHTTPError(error).message
      })
    }
  }
  // The save waits, because toggling and resizing change the display many times in a row.
  const saveListDisplaySoon = useDebounceFn(sendListDisplay, 500)
  useEventListener(document, 'visibilitychange', () => {
    // A closing tab cannot wait for an earlier request before starting its final save.
    if (document.visibilityState === 'hidden') sendListDisplay()
  })

  const hasAdminRole = computed(() => {
    return hasRole('Admin')
  })

  const hasRole = (role) => {
    return roles.value.some(r => r === role)
  }

  return {
    user,
    userID,
    firstName,
    lastName,
    avatar,
    hasAdminRole,
    hasRole,
    email,
    teams,
    undoSendSeconds,
    listDisplay,
    permissions,
    roles,
    getFullName,
    getInitials,
    hasAdminTabPermissions,
    hasReportTabPermissions,
    setCurrentUser,
    getCurrentUser,
    clearAvatar,
    setAvatar,
    updateUserAvailability,
    updatePreferences,
    updateListDisplay,
    can
  }
})
