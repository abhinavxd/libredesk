<template>
  <Dialog v-model:open="extras.interactiveDialogOpen">
    <DialogContent class="sm:max-w-[480px]">
      <DialogHeader>
        <DialogTitle>{{ t('conversation.interactive.title') }}</DialogTitle>
        <DialogDescription>{{ t('conversation.interactive.description') }}</DialogDescription>
      </DialogHeader>
      <form class="grid gap-4" @submit.prevent="save">
        <RadioGroup v-model="form.type" class="flex gap-4">
          <div class="flex items-center gap-2">
            <RadioGroupItem :id="ids.button" value="button" />
            <Label :for="ids.button">{{ t('conversation.interactive.type.button') }}</Label>
          </div>
          <div class="flex items-center gap-2">
            <RadioGroupItem :id="ids.list" value="list" />
            <Label :for="ids.list">{{ t('conversation.interactive.type.list') }}</Label>
          </div>
        </RadioGroup>

        <div v-if="form.type === 'button'" class="grid gap-2">
          <Label>{{ t('conversation.interactive.buttons', { max: L.buttons, chars: L.buttonTitle }) }}</Label>
          <div v-for="(b, i) in form.buttons" :key="i" class="flex gap-2">
            <Input
              v-model="b.title"
              :maxlength="L.buttonTitle"
              :aria-label="t('conversation.interactive.buttonN', { n: i + 1 })"
              :placeholder="t('conversation.interactive.buttonN', { n: i + 1 })"
            />
            <Button type="button" variant="ghost" size="icon" :aria-label="t('globals.messages.delete')" @click="form.buttons.splice(i, 1)">
              <X class="h-4 w-4" />
            </Button>
          </div>
          <Button
            v-if="form.buttons.length < L.buttons"
            type="button"
            variant="outline"
            size="sm"
            class="w-max"
            @click="form.buttons.push({ title: '' })"
          >
            {{ t('conversation.interactive.addButton') }}
          </Button>
        </div>

        <div v-else class="grid gap-2">
          <Label :for="ids.listButton">{{ t('conversation.interactive.listButton', { chars: L.listButton }) }}</Label>
          <Input :id="ids.listButton" v-model="form.list_button" :maxlength="L.listButton" />
          <Label>{{ t('conversation.interactive.rows', { max: L.rows }) }}</Label>
          <div v-for="(r, i) in form.rows" :key="i" class="grid grid-cols-[1fr_1fr_auto] gap-2">
            <Input
              v-model="r.title"
              :maxlength="L.rowTitle"
              :aria-label="t('conversation.interactive.rowTitle', { n: i + 1 })"
              :placeholder="t('conversation.interactive.rowTitle', { n: i + 1 })"
            />
            <Input
              v-model="r.description"
              :maxlength="L.rowDescription"
              :aria-label="t('conversation.interactive.rowDescription', { n: i + 1 })"
              :placeholder="t('conversation.interactive.rowDescriptionPlaceholder')"
            />
            <Button type="button" variant="ghost" size="icon" :aria-label="t('globals.messages.delete')" @click="form.rows.splice(i, 1)">
              <X class="h-4 w-4" />
            </Button>
          </div>
          <Button
            v-if="form.rows.length < L.rows"
            type="button"
            variant="outline"
            size="sm"
            class="w-max"
            @click="form.rows.push({ title: '', description: '' })"
          >
            {{ t('conversation.interactive.addRow') }}
          </Button>
        </div>

        <div class="grid gap-1.5">
          <Label :for="ids.footer">{{ t('conversation.interactive.footer') }}</Label>
          <Input :id="ids.footer" v-model="form.footer" :maxlength="L.footer" />
        </div>

        <p v-if="problem" class="text-sm text-destructive" role="alert">
          {{ t('conversation.interactive.problem.' + problem) }}
        </p>

        <DialogFooter>
          <Button type="button" variant="ghost" @click="extras.interactiveDialogOpen = false">
            {{ t('globals.messages.cancel') }}
          </Button>
          <Button type="submit">{{ t('globals.messages.save') }}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { computed, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { X } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@shared-ui/components/ui/radio-group'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@shared-ui/components/ui/dialog'
import { useReplyExtras } from './useReplyExtras.js'
import { INTERACTIVE_LIMITS as L, emptyInteractive, interactivePayload, interactiveProblem } from './messaging.js'

const { t } = useI18n()
const { extras } = useReplyExtras()
const ids = { button: useId(), list: useId(), listButton: useId(), footer: useId() }
const form = reactive(emptyInteractive())
const submitted = ref(false)

watch(
  () => extras.interactiveDialogOpen,
  (open) => {
    if (!open) return
    const current = extras.interactive
    Object.assign(form, emptyInteractive(current?.type || 'button'))
    if (current) {
      form.footer = current.footer || ''
      if (current.type === 'list') {
        form.list_button = current.list_button || ''
        form.rows = (current.rows || []).map((r) => ({ title: r.title, description: r.description || '' }))
      } else {
        form.buttons = (current.buttons || []).map((b) => ({ title: b.title }))
      }
    }
    submitted.value = false
  }
)

// The body is the reply text, checked when sending, so a placeholder stands in for it here.
const problem = computed(() => (submitted.value ? interactiveProblem(form, '-') : ''))

const save = () => {
  submitted.value = true
  if (interactiveProblem(form, '-')) return
  extras.interactive = interactivePayload(form)
  extras.interactiveDialogOpen = false
}
</script>
