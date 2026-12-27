import { onScopeDispose, ref, shallowRef, watch } from 'vue'
import { useTimeoutFn } from '@vueuse/core'
import { handleHTTPError } from '@shared-ui/utils/http.js'

// Loads a report again when its parameters change, after a delay that lets someone pick several filters first.
// A background reload neither counts as loading nor replaces the numbers with an error.
export function useReport(load, getParams, { delay = 300 } = {}) {
  const data = shallowRef(null)
  const loading = ref(false)
  const error = ref('')
  let controller

  const reload = async ({ background = false } = {}) => {
    const params = getParams()
    // A slow request that every refresh cancelled would never finish.
    if (!params || (background && controller)) return
    controller?.abort()
    const request = new AbortController()
    controller = request
    if (!background) {
      loading.value = true
      error.value = ''
    }
    try {
      const response = await load(params, { signal: request.signal })
      if (controller !== request) return
      data.value = response.data.data
      error.value = ''
    } catch (err) {
      if (controller === request && !(background && data.value)) error.value = handleHTTPError(err).message
    } finally {
      if (controller === request) {
        controller = undefined
        loading.value = false
      }
    }
  }

  const { start } = useTimeoutFn(() => reload(), delay, { immediate: false })
  watch(
    () => JSON.stringify(getParams()),
    (params) => {
      const isFirst = !data.value && !loading.value && !error.value
      if (!params || isFirst) return reload()
      controller?.abort()
      controller = undefined
      loading.value = true
      start()
    },
    { immediate: true }
  )
  onScopeDispose(() => controller?.abort())

  return { data, loading, error, reload }
}
