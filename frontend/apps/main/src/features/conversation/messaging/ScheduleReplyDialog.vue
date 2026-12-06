<template>
  <Dialog v-model:open="extras.scheduleDialogOpen">
    <DialogContent class="sm:max-w-[420px]">
      <DialogHeader>
        <DialogTitle>{{ t('conversation.schedule.title') }}</DialogTitle>
        <DialogDescription>{{ t('conversation.schedule.description') }}</DialogDescription>
      </DialogHeader>
      <form class="grid gap-4" @submit.prevent="save">
        <div class="flex flex-wrap gap-2">
          <Button
            v-for="preset in presets"
            :key="preset.key"
            type="button"
            variant="outline"
            size="sm"
            @click="value = toLocalInputValue(preset.at)"
          >
            {{ t('conversation.schedule.preset.' + preset.key) }}
          </Button>
        </div>
        <div class="grid gap-1.5">
          <Label :for="inputId">{{ t('conversation.schedule.when') }}</Label>
          <Input :id="inputId" v-model="value" type="datetime-local" :min="minValue" :max="maxValue" />
          <p v-if="problem" class="text-sm text-destructive" role="alert">
            {{ t('conversation.schedule.problem.' + problem) }}
          </p>
          <p v-else-if="isWhatsApp" class="text-xs text-muted-foreground">
            {{ t('conversation.schedule.whatsappWindowHint') }}
          </p>
        </div>
        <DialogFooter>
          <Button type="button" variant="ghost" @click="extras.scheduleDialogOpen = false">
            {{ t('globals.messages.cancel') }}
          </Button>
          <Button type="submit">{{ t('conversation.schedule.confirm') }}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@shared-ui/components/ui/dialog'
import { useReplyExtras } from './useReplyExtras.js'
import { MAX_SCHEDULE_MS, MIN_SCHEDULE_MS, schedulePresets, scheduleProblem, toLocalInputValue } from './messaging.js'

defineProps({
  isWhatsApp: { type: Boolean, default: false }
})

const { t } = useI18n()
const { extras } = useReplyExtras()
const inputId = useId()
const value = ref('')
const submitted = ref(false)
const presets = ref([])
const minValue = ref('')
const maxValue = ref('')

watch(
  () => extras.scheduleDialogOpen,
  (open) => {
    if (!open) return
    const now = new Date()
    presets.value = schedulePresets(now)
    minValue.value = toLocalInputValue(new Date(now.getTime() + MIN_SCHEDULE_MS))
    maxValue.value = toLocalInputValue(new Date(now.getTime() + MAX_SCHEDULE_MS))
    value.value = toLocalInputValue(extras.scheduledAt || presets.value[0].at)
    submitted.value = false
  }
)

const problem = computed(() => (submitted.value ? scheduleProblem(new Date(value.value)) : ''))

const save = () => {
  submitted.value = true
  if (scheduleProblem(new Date(value.value))) return
  extras.scheduledAt = new Date(value.value)
  extras.scheduleDialogOpen = false
}
</script>
