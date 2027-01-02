<template>
  <div ref="root">
    <div class="p-3 pb-2">
      <Input
        v-model="search"
        type="search"
        class="h-8 max-lg:h-11"
        :placeholder="t('globals.terms.search')"
        :aria-label="t('globals.terms.search')"
      />
    </div>

    <div class="max-h-[min(22rem,45vh)] overflow-y-auto overscroll-contain px-2 pb-2">
      <Draggable
        v-model="shownFields"
        item-key="key"
        handle=".drag-handle"
        ghost-class="drag-ghost"
        :animation="reducedMotion === 'reduce' ? 0 : 150"
        :disabled="!!search"
      >
        <template #item="{ element: field, index }">
          <div :data-field="field.key" class="group/reorder flex items-center gap-2 rounded-md pl-1 can-hover:hover:bg-accent">
            <GripVertical
              class="drag-handle size-4 shrink-0 cursor-grab text-muted-foreground active:cursor-grabbing"
              :class="{ invisible: search }"
              aria-hidden="true"
            />
            <label class="flex min-w-0 flex-1 cursor-pointer items-center gap-2 py-1.5 text-sm max-lg:min-h-11">
              <Checkbox checked @update:checked="toggle(field.key)" />
              <span class="truncate">{{ field.label }}</span>
            </label>
            <ReorderButtons
              v-if="!search"
              class="max-lg:[&>button]:size-11"
              :index="index"
              :length="shownFields.length"
              @move="(step) => move(field.key, step)"
            />
          </div>
        </template>
      </Draggable>
      <div v-if="shownFields.length && hiddenFields.length" class="my-1.5 border-t border-border" />
      <label v-for="field in hiddenFields" :key="field.key" :data-field="field.key" :class="ROW_CLASS">
        <Checkbox :checked="false" :disabled="!canAdd" @update:checked="toggle(field.key)" />
        <span class="truncate">{{ field.label }}</span>
      </label>
    </div>
  </div>
</template>

<script setup>
const ROW_CLASS =
  'flex cursor-pointer items-center gap-2 rounded-md py-1.5 pl-7 pr-2 text-sm max-lg:min-h-11 can-hover:hover:bg-accent'

import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { usePreferredReducedMotion } from '@vueuse/core'
import { GripVertical } from 'lucide-vue-next'
import Draggable from 'vuedraggable'
import ReorderButtons from '@shared-ui/components/ReorderButtons.vue'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { Input } from '@shared-ui/components/ui/input'

const props = defineProps({
  options: { type: Array, required: true },
  // The ticked options, in order.
  shown: { type: Array, required: true },
  canAdd: { type: Boolean, required: true }
})
const emit = defineEmits(['toggle', 'move', 'reorder'])

const { t } = useI18n()
const reducedMotion = usePreferredReducedMotion()

const search = ref('')
const matches = (field) => field.label.toLowerCase().includes(search.value.trim().toLowerCase())

const shownFields = computed({
  get: () => props.shown.filter(matches),
  set: (fields) => emit('reorder', fields.map((field) => field.key))
})
const hiddenFields = computed(() => {
  const shown = new Set(props.shown.map((field) => field.key))
  return props.options.filter((field) => !shown.has(field.key) && matches(field))
})

const root = ref(null)
const rowOf = (key) => root.value?.querySelector(`[data-field="${CSS.escape(key)}"]`)
const checkboxOf = (key) => rowOf(key)?.querySelector('[role="checkbox"]')

// A ticked field moves to the other group, so the focus follows it. The list scrolls along only for the keyboard.
const toggle = async (key) => {
  const byKeyboard = checkboxOf(key)?.matches(':focus-visible')
  emit('toggle', key)
  await nextTick()
  checkboxOf(key)?.focus({ preventScroll: !byKeyboard })
}

// Moving a row drops its focus. At either end the button turns off, so the other one takes it.
const move = async (key, step) => {
  emit('move', key, step)
  await nextTick()
  const buttons = [...(rowOf(key)?.querySelectorAll('button:not([role="checkbox"])') || [])]
  if (step > 0) buttons.reverse()
  buttons.find((button) => !button.disabled)?.focus()
}
</script>
