<template>
  <div ref="root" class="overflow-hidden">
    <div class="flex items-center gap-1 border-b border-border p-2">
      <Button id="card-back" type="button" variant="ghost" size="sm" class="min-w-0 px-2 text-sm max-lg:h-11" :aria-label="t('globals.messages.back')" @click="goBack">
        <ChevronLeft aria-hidden="true" /><span class="truncate">{{ title }}</span>
      </Button>
      <DropdownMenu v-if="!place">
        <DropdownMenuTrigger as-child>
          <Button type="button" variant="ghost" size="sm" class="ml-auto px-2 font-normal text-muted-foreground max-lg:h-11">
            {{ t('conversation.list.startFrom') }}<ChevronDown aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem v-for="(labelKey, key) in CARD_TEMPLATE_LABELS" :key="key" @select="display.startCardFrom(key)">
            {{ t(labelKey) }}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>

    <div v-if="!place" class="space-y-3 p-3" :class="[PAGE_CLASS, slideFrom]">
      <Button
        v-for="(labelKey, key) in PLACE_LABELS"
        :id="`card-place-${key}`"
        :key="key"
        type="button"
        variant="ghost"
        class="-mx-2 h-auto w-[calc(100%+1rem)] px-2 py-1 text-left font-normal"
        @click="openPlace(key)"
      >
        <span class="min-w-0 flex-1">
          <span class="block">{{ t(labelKey) }}</span>
          <span class="block truncate text-xs text-muted-foreground">{{ summaryOf(key) }}</span>
        </span>
        <ChevronRight class="text-muted-foreground" aria-hidden="true" />
      </Button>

      <div class="flex items-center justify-between gap-4">
        <Label for="card-subject" class="font-normal">{{ t('globals.terms.subject') }}</Label>
        <Switch id="card-subject" :checked="!card.hide_subject" @update:checked="(shown) => display.updateCard({ hide_subject: !shown })" />
      </div>
      <div class="flex items-center justify-between gap-4">
        <Label for="card-picture" class="font-normal">{{ t('globals.terms.picture') }}</Label>
        <Select :model-value="card.picture" @update:model-value="(picture) => display.updateCard({ picture })">
          <SelectTrigger id="card-picture" class="h-8 w-36 max-lg:h-11"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="photo">{{ t('globals.terms.contactPhoto') }}</SelectItem>
            <SelectItem value="channel">{{ t('globals.terms.channelIcon') }}</SelectItem>
            <SelectItem value="none">{{ t('globals.terms.none') }}</SelectItem>
          </SelectContent>
        </Select>
      </div>
      <div class="flex items-center justify-between gap-4">
        <Label for="card-assignee" class="font-normal">{{ t('globals.terms.assignee') }}</Label>
        <Switch id="card-assignee" :checked="!card.hide_assignee" @update:checked="(shown) => display.updateCard({ hide_assignee: !shown })" />
      </div>
      <div class="flex items-center justify-between gap-4">
        <Label for="card-compact" class="font-normal">{{ t('globals.terms.compact') }}</Label>
        <Switch id="card-compact" :checked="card.compact" @update:checked="(compact) => display.updateCard({ compact })" />
      </div>
    </div>

    <div v-else-if="adding" :class="[PAGE_CLASS, slideFrom]">
      <div class="p-3 pb-2">
        <Input
          id="card-field-search"
          v-model="search"
          type="search"
          class="h-8 max-lg:h-11"
          :placeholder="t('globals.terms.search')"
          :aria-label="t('globals.terms.search')"
        />
      </div>
      <div class="max-h-[min(22rem,45vh)] overflow-y-auto overscroll-contain px-2 pb-2">
        <Button
          v-for="field in addable"
          :key="field.key"
          type="button"
          variant="ghost"
          size="sm"
          class="w-full justify-start text-sm font-normal max-lg:h-11"
          @click="addField(field.key)"
        >
          <span class="truncate">{{ field.label }}</span>
        </Button>
      </div>
    </div>

    <div v-else class="space-y-2 p-2" :class="[PAGE_CLASS, slideFrom]">
      <Draggable
        v-model="shownFields"
        item-key="key"
        handle=".drag-handle"
        ghost-class="drag-ghost"
        class="max-h-[min(22rem,45vh)] overflow-y-auto overscroll-contain"
        :animation="reducedMotion === 'reduce' ? 0 : 150"
      >
        <template #item="{ element: field, index }">
          <div class="group/reorder flex items-center gap-2 rounded-md pl-1 can-hover:hover:bg-accent">
            <GripVertical class="drag-handle size-4 shrink-0 cursor-grab text-muted-foreground active:cursor-grabbing" aria-hidden="true" />
            <span class="min-w-0 flex-1 truncate py-1.5 text-sm">{{ field.label }}</span>
            <ReorderButtons class="max-lg:[&>button]:size-11" :index="index" :length="shownFields.length" @move="(step) => display.moveCardField(place, field.key, step)" />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              class="size-7 shrink-0 max-lg:size-11"
              data-remove
              :aria-label="`${t('globals.terms.remove')} ${field.label}`"
              @click="removeField(field.key, index)"
            >
              <X aria-hidden="true" />
            </Button>
          </div>
        </template>
      </Draggable>
      <p v-if="hasHiddenTexts" class="px-1 text-xs text-muted-foreground">{{ t('conversation.list.underMessage.description') }}</p>
      <Button
        v-if="addable.length"
        id="card-add-field"
        type="button"
        variant="ghost"
        size="sm"
        class="w-full justify-start text-sm max-lg:h-11"
        :disabled="!display.canAddCardField.value"
        @click="openAdding"
      >
        <Plus aria-hidden="true" />{{ t('globals.messages.addField') }}
      </Button>
    </div>
  </div>
</template>

<script setup>
const PLACE_LABELS = {
  top: 'conversation.list.nextToName',
  bottom: 'conversation.list.underMessage'
}
const PAGE_CLASS = 'animate-in fade-in-0 duration-150 ease-out motion-reduce:animate-none'

import { computed, nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { usePreferredReducedMotion } from '@vueuse/core'
import { ChevronDown, ChevronLeft, ChevronRight, GripVertical, Plus, X } from 'lucide-vue-next'
import Draggable from 'vuedraggable'
import { useIsMobile } from '@shared-ui/composables'
import ReorderButtons from '@shared-ui/components/ReorderButtons.vue'
import { Button } from '@shared-ui/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import { Switch } from '@shared-ui/components/ui/switch'
import { CARD_TEMPLATE_LABELS } from '@main/features/conversation/list/cardTemplates'
import { MAX_CARD_TEXTS } from '@main/features/conversation/list/listFields'

const props = defineProps({
  // From useConversationListDisplay.
  display: { type: Object, required: true }
})
const emit = defineEmits(['back'])

const { t } = useI18n()
const isMobile = useIsMobile()
const reducedMotion = usePreferredReducedMotion()

// '' for the card page, or a key of PLACE_LABELS for its fields.
const place = ref('')
const adding = ref(false)
const search = ref('')
const slideFrom = ref('slide-in-from-right-2')

const card = computed(() => props.display.card.value)
const title = computed(() => {
  if (adding.value) return t('globals.messages.addField')
  return t(PLACE_LABELS[place.value] || 'conversation.list.customizeCard')
})
const summaryOf = (key) =>
  props.display.cardFields(key).map((field) => field.label).join(', ') || t('globals.terms.none')

const shownFields = computed({
  get: () => props.display.cardFields(place.value),
  set: (fields) => props.display.setCardFieldOrder(place.value, fields.map((field) => field.key))
})
const hasHiddenTexts = computed(
  () => shownFields.value.filter((field) => !field.mark).length > MAX_CARD_TEXTS
)
const addable = computed(() => {
  const text = search.value.trim().toLowerCase()
  return props.display
    .cardFieldOptions(place.value)
    .filter((field) => !card.value[place.value].includes(field.key) && field.label.toLowerCase().includes(text))
})

// The control that was used leaves with its page, so the focus moves to where the next action is.
const root = ref(null)
const focusOn = (selector) => nextTick(() => root.value?.querySelector(selector)?.focus())
onMounted(() => focusOn('#card-back'))

const openPlace = (key) => {
  slideFrom.value = 'slide-in-from-right-2'
  place.value = key
  focusOn('#card-back')
}
const openAdding = () => {
  slideFrom.value = 'slide-in-from-right-2'
  adding.value = true
  // On a phone the keyboard would cover the fields.
  focusOn(isMobile.value ? '#card-back' : '#card-field-search')
}
const closeAdding = () => {
  slideFrom.value = 'slide-in-from-left-2'
  adding.value = false
  search.value = ''
  // Adding the last field takes the button away or turns it off.
  focusOn(addable.value.length && props.display.canAddCardField.value ? '#card-add-field' : '#card-back')
}
const goBack = () => {
  if (adding.value) return closeAdding()
  if (!place.value) return emit('back')
  slideFrom.value = 'slide-in-from-left-2'
  const left = place.value
  place.value = ''
  focusOn(`#card-place-${left}`)
}
const addField = (key) => {
  props.display.toggleCardField(place.value, key)
  closeAdding()
}
const removeField = (key, index) => {
  props.display.toggleCardField(place.value, key)
  const next = Math.min(index, shownFields.value.length - 1)
  focusOn(next < 0 ? '#card-add-field' : `.group\\/reorder:nth-child(${next + 1}) [data-remove]`)
}
</script>
