import { ref, computed } from 'vue'
import { defineStore } from 'pinia'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@/api'
import { EMITTER_EVENTS } from '@/constants/emitterEvents'
import { useEmitter } from '@/composables/useEmitter'

export const useCustomAttributeStore = defineStore('customAttributes', () => {
    const attributes = ref([])
    const emitter = useEmitter()
    const contactAttributeOptions = computed(() => {
        return attributes.value
            .filter(att => att.applies_to === 'contact')
            .map(att => ({
                label: att.name,
                value: String(att.id),
                ...att,
            }))
    })
    const conversationAttributeOptions = computed(() => {
        return attributes.value
            .filter(att => att.applies_to === 'conversation')
            .map(att => ({
                label: att.name,
                value: String(att.id),
                ...att,
            }))
    })
    let inflight = null
    const hasFetched = ref(false)
    const loadCustomAttributes = () => {
        if (inflight) return inflight
        inflight = api.getCustomAttributes()
            .then(response => {
                attributes.value = response?.data?.data || []
                hasFetched.value = true
            })
            .catch(error => {
                emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
                    variant: 'destructive',
                    description: handleHTTPError(error).message
                })
            })
            .finally(() => { inflight = null })
        return inflight
    }
    const fetchCustomAttributes = () => hasFetched.value ? Promise.resolve() : loadCustomAttributes()
    const refreshCustomAttributes = () => loadCustomAttributes()
    return {
        attributes,
        hasFetched,
        conversationAttributeOptions,
        contactAttributeOptions,
        fetchCustomAttributes,
        refreshCustomAttributes,
    }
})
