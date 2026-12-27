<template>
  <Popover @update:open="onOpenChange">
    <PopoverAnchor as-child :element="placement.anchor">
      <PopoverTrigger as-child>
        <Button
          ref="trigger"
          type="button"
          variant="ghost"
          size="icon"
          class="size-11 shrink-0 text-muted-foreground hover:text-foreground focus-visible:text-foreground data-[state=open]:text-foreground lg:size-7"
          v-bind="$attrs"
          :aria-label="t('globals.terms.display')"
          :title="t('globals.terms.display')"
        >
          <SlidersHorizontal aria-hidden="true" />
        </Button>
      </PopoverTrigger>
    </PopoverAnchor>
    <PopoverContent :side="placement.side" :align="placement.align" class="w-80 p-0">
      <ConversationCardEditor v-if="editingCard" :display="display" @back="leaveCard" />

      <!-- Small screens always show cards. -->
      <div v-if="!isMobile && !editingCard" class="flex items-center justify-between gap-4 p-3 text-sm">
        <span>{{ t('globals.terms.layout') }}</span>
        <Tabs :model-value="display.layout.value" @update:model-value="setLayout">
          <TabsList class="h-7 p-0.5" :aria-label="t('globals.terms.layout')">
            <TabsTrigger value="cards" class="gap-1.5 px-2 text-xs">
              <Rows3 class="size-3.5" aria-hidden="true" />{{ t('globals.terms.card', 2) }}
            </TabsTrigger>
            <TabsTrigger value="table" class="gap-1.5 px-2 text-xs">
              <Table2 class="size-3.5" aria-hidden="true" />{{ t('globals.terms.table') }}
            </TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      <template v-if="display.isTable.value && !editingCard">
        <div class="space-y-3 border-b border-border px-3 pb-3">
          <div class="flex items-center justify-between gap-4">
            <Label for="list-compact" class="font-normal">{{ t('globals.terms.compact') }}</Label>
            <Switch
              id="list-compact"
              :checked="display.compact.value"
              @update:checked="(compact) => display.update({ compact })"
            />
          </div>

          <div class="flex items-center justify-between gap-4">
            <Label for="list-open-chat" class="font-normal">{{ t('globals.messages.openChat') }}</Label>
            <Select
              :model-value="display.opensFullWidth.value ? 'full' : 'beside'"
              @update:model-value="(open_chat) => display.update({ open_chat })"
            >
              <SelectTrigger id="list-open-chat" class="h-8 w-36"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="beside">{{ t('conversation.list.besideList') }}</SelectItem>
                <SelectItem value="full">{{ t('globals.terms.fullWidth') }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>

        <div class="p-3 pb-2">
          <Input
            v-model="search"
            type="search"
            class="h-8"
            :placeholder="t('globals.terms.search')"
            :aria-label="t('globals.terms.search')"
          />
        </div>

        <div class="max-h-[min(22rem,45vh)] overflow-y-auto overscroll-contain px-2 pb-2">
          <Draggable
            v-model="shownColumns"
            item-key="key"
            handle=".drag-handle"
            ghost-class="drag-ghost"
            :animation="reducedMotion === 'reduce' ? 0 : 150"
            :disabled="!!search"
          >
            <template #item="{ element: column, index }">
              <div class="group/reorder flex items-center gap-2 rounded-md pl-1 can-hover:hover:bg-accent">
                <GripVertical
                  class="drag-handle size-4 shrink-0 cursor-grab text-muted-foreground active:cursor-grabbing"
                  :class="{ invisible: search }"
                  aria-hidden="true"
                />
                <label class="flex min-w-0 flex-1 cursor-pointer items-center gap-2 py-1.5 text-sm">
                  <Checkbox checked @update:checked="display.toggleColumn(column.key)" />
                  <span class="truncate">{{ column.label }}</span>
                </label>
                <ReorderButtons
                  v-if="!search"
                  :index="index"
                  :length="shownColumns.length"
                  @move="(step) => display.moveColumn(column.key, step)"
                />
              </div>
            </template>
          </Draggable>
          <div v-if="shownColumns.length && hiddenColumns.length" class="my-1.5 border-t border-border" />
          <label
            v-for="column in hiddenColumns"
            :key="column.key"
            class="flex cursor-pointer items-center gap-2 rounded-md py-1.5 pl-7 pr-2 text-sm can-hover:hover:bg-accent"
          >
            <Checkbox :checked="false" :disabled="!display.canAddColumn.value" @update:checked="display.toggleColumn(column.key)" />
            <span class="truncate">{{ column.label }}</span>
          </label>
        </div>

        <div class="border-t border-border p-2">
          <Button type="button" variant="ghost" size="sm" class="w-full justify-start" @click="display.reset">
            <RotateCcw class="!size-3.5" aria-hidden="true" />{{ t('globals.messages.resetToDefault') }}
          </Button>
        </div>
      </template>

      <div v-else-if="!editingCard" class="space-y-2 px-3 pb-3 max-lg:pt-3">
        <RadioGroup
          class="grid grid-cols-2 gap-2"
          :model-value="display.cardStyle.value"
          :aria-label="t('globals.terms.card', 2)"
          @update:model-value="(card_style) => display.update({ card_style })"
        >
          <Label
            v-for="style in CARD_STYLES"
            :key="style.key"
            :for="`card-style-${style.key}`"
            class="cursor-pointer space-y-2 rounded-md border border-border p-2 font-normal transition-[background-color,border-color,transform] duration-150 ease-out has-[[data-state=checked]]:border-primary motion-safe:active:scale-[0.98] can-hover:hover:bg-accent"
          >
            <span class="flex h-20 flex-col justify-between" aria-hidden="true">
              <span v-for="card in style.cards" :key="card" class="flex items-start gap-1.5">
                <span v-if="style.photo" class="size-3 shrink-0 rounded-full bg-muted-foreground/40" />
                <span class="flex-1 space-y-1 pt-0.5">
                  <span class="flex items-center gap-0.5">
                    <span class="mr-auto h-1 w-1/3 rounded-full bg-muted-foreground/60" />
                    <template v-if="style.details === 'top'"><span v-for="icon in 3" :key="icon" class="size-1 rounded-full bg-muted-foreground" /></template>
                    <span class="h-1 w-2.5 rounded-full bg-muted-foreground/25" />
                  </span>
                  <span v-if="style.subject" class="block h-1 w-3/4 rounded-full bg-muted-foreground/25" />
                  <span class="block h-1 rounded-full bg-muted-foreground/25" />
                  <span v-if="style.details === 'below'" class="flex gap-0.5"><span v-for="icon in 3" :key="icon" class="size-1 rounded-full bg-muted-foreground" /></span>
                </span>
              </span>
            </span>
            <span class="flex items-center gap-2">
              <RadioGroupItem :id="`card-style-${style.key}`" :value="style.key" />{{ t(CARD_TEMPLATE_LABELS[style.key]) }}
            </span>
          </Label>
          <div v-if="display.hasCustomCard.value" class="col-span-2 flex items-center gap-2 rounded-md border border-border py-1 pl-2 pr-1 has-[[data-state=checked]]:border-primary">
            <RadioGroupItem id="card-style-custom" :value="CUSTOM_CARD" />
            <Label for="card-style-custom" class="flex flex-1 cursor-pointer items-center self-stretch font-normal">{{ t('globals.terms.custom') }}</Label>
            <Button ref="editButton" type="button" variant="ghost" size="sm" class="h-7 px-2 font-normal max-lg:h-11" @click="editCard">
              {{ t('globals.messages.edit') }}<ChevronRight aria-hidden="true" />
            </Button>
          </div>
        </RadioGroup>

        <Button v-if="!display.hasCustomCard.value" ref="editButton" type="button" variant="ghost" size="sm" class="w-full justify-between px-2 font-normal max-lg:h-11" @click="editCard">
          {{ t('conversation.list.customizeCard') }}<ChevronRight aria-hidden="true" />
        </Button>
      </div>
    </PopoverContent>
  </Popover>
</template>

<script setup>
// `details` is where the small picture shows the channel, SLA, priority and waiting time.
const CARD_STYLES = [
  { key: 'default', cards: 2, photo: true, subject: true, details: 'top' },
  { key: 'compact', cards: 3, photo: false, subject: false, details: 'top' },
  { key: 'simple', cards: 2, photo: true, subject: true, details: '' },
  { key: 'details_below', cards: 2, photo: true, subject: true, details: 'below' }
]

import { computed, nextTick, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { usePreferredReducedMotion } from '@vueuse/core'
import { ChevronRight, GripVertical, RotateCcw, Rows3, SlidersHorizontal, Table2 } from 'lucide-vue-next'
import Draggable from 'vuedraggable'
import { useIsMobile } from '@shared-ui/composables'
import ReorderButtons from '@shared-ui/components/ReorderButtons.vue'
import { Button } from '@shared-ui/components/ui/button'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { RadioGroup, RadioGroupItem } from '@shared-ui/components/ui/radio-group'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import { Switch } from '@shared-ui/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import ConversationCardEditor from '@main/features/conversation/list/ConversationCardEditor.vue'
import { CARD_TEMPLATE_LABELS, CUSTOM_CARD } from '@main/features/conversation/list/cardTemplates'

defineOptions({ inheritAttrs: false })

const props = defineProps({
  // From useConversationListDisplay.
  display: { type: Object, required: true }
})

const { t } = useI18n()
const isMobile = useIsMobile()
const reducedMotion = usePreferredReducedMotion()

const search = ref('')
const matches = (field) => field.label.toLowerCase().includes(search.value.trim().toLowerCase())

const route = useRoute()
const router = useRouter()
const setLayout = (layout) => {
  search.value = ''
  props.display.update({ layout })
  // A full width chat hides the table, so the chat closes to show it.
  if (props.display.opensFullWidth.value && route.params.uuid) {
    router.push({ name: String(route.name).replace(/-conversation$/, ''), params: { ...route.params, uuid: undefined } })
  }
}

// The menu stays where it opened, because switching layouts moves the button.
const trigger = ref(null)
const placement = shallowRef({})
const onOpenChange = (open) => {
  search.value = ''
  editingCard.value = false
  if (!open) return
  const rect = trigger.value.$el.getBoundingClientRect()
  // Beside the cards, so they stay in view while they change.
  const besideList = !isMobile.value && !props.display.isTable.value
  placement.value = {
    anchor: { getBoundingClientRect: () => rect },
    side: besideList ? 'right' : 'bottom',
    align: besideList ? 'start' : 'end'
  }
}
const editingCard = ref(false)
const editCard = () => {
  props.display.openCustomCard()
  editingCard.value = true
}
const editButton = ref(null)
const leaveCard = () => {
  editingCard.value = false
  nextTick(() => editButton.value?.$el.focus())
}

const shownColumns = computed({
  get: () => props.display.columns.value.filter(matches),
  set: (columns) => props.display.setColumnOrder(columns.map((column) => column.key))
})
const hiddenColumns = computed(() => {
  const shown = new Set(props.display.columns.value.map((column) => column.key))
  return props.display.columnOptions.value.filter((field) => !shown.has(field.key) && matches(field))
})
</script>
