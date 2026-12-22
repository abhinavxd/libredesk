<template>
  <Button
    type="button"
    variant="ghost"
    size="icon"
    class="h-7 w-7 text-muted-foreground hover:text-foreground hover:bg-accent"
    @click="copy"
  >
    <Check v-if="copied" class="h-4 w-4 text-success" />
    <Copy v-else class="h-4 w-4" />
  </Button>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { Button } from '@shared-ui/components/ui/button'
import { Copy, Check } from 'lucide-vue-next'

const props = defineProps({
  text: { type: String, required: true }
})

const { t } = useI18n()
const emitter = useEmitter()
const copied = ref(false)

const copy = async () => {
  try {
    await navigator.clipboard.writeText(props.text)
  } catch {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: t('globals.messages.somethingWentWrong')
    })
    return
  }
  copied.value = true
  setTimeout(() => {
    copied.value = false
  }, 1500)
}
</script>
