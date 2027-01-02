<template>
  <Popover v-model:open="isOpen">
    <PopoverAnchor as-child>
      <div class="group/display absolute bottom-3 left-3 z-20 flex items-center rounded-lg border border-border bg-popover p-1 shadow-md">
        <!-- Small screens always show cards. -->
        <Tabs v-if="!isMobile" :model-value="display.layout.value" @update:model-value="display.setLayout">
          <TabsList :highlight="false" class="h-auto gap-0.5 bg-transparent p-0" :aria-label="t('globals.terms.layout')">
            <TabsTrigger
              v-for="layout in layouts"
              :key="layout.value"
              :value="layout.value"
              class="h-7 px-2 data-[state=active]:bg-accent max-lg:h-11 max-lg:px-4"
              :aria-label="layout.label"
              :title="layout.label"
            >
              <component :is="layout.icon" class="size-4" aria-hidden="true" />
            </TabsTrigger>
          </TabsList>
        </Tabs>
        <div
          class="grid grid-cols-[1fr] transition-[grid-template-columns,opacity] duration-150 ease-out motion-reduce:transition-none"
          :class="{ [HIDDEN_UNTIL_HOVER]: !isMobile && !isOpen }"
        >
          <div class="min-w-0 overflow-hidden">
            <PopoverTrigger as-child>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                class="h-7 w-8 text-muted-foreground hover:text-foreground focus-visible:text-foreground focus-visible:ring-inset data-[state=open]:text-foreground max-lg:h-11 max-lg:w-12"
                :class="{ 'ml-0.5': !isMobile }"
                :aria-label="t('globals.terms.display')"
                :title="t('globals.terms.display')"
              >
                <SlidersHorizontal aria-hidden="true" />
              </Button>
            </PopoverTrigger>
          </div>
        </div>
      </div>
    </PopoverAnchor>
    <PopoverContent side="top" align="start" class="p-0" :class="display.isTable.value ? 'w-80' : 'w-64'">
      <RadioGroup
        v-if="!display.isTable.value"
        class="gap-1 p-2"
        :model-value="display.cardStyle.value"
        :aria-label="t('globals.terms.card', 2)"
        @update:model-value="(card_style) => display.update({ card_style })"
      >
        <Label
          v-for="style in display.cardStyles"
          :key="style"
          :for="`card-style-${style}`"
          class="flex min-h-12 cursor-pointer items-center gap-3 rounded-md px-2 font-normal transition-colors duration-150 has-[[data-state=checked]]:bg-accent can-hover:hover:bg-accent"
        >
          <span class="w-20 shrink-0 space-y-1.5" aria-hidden="true">
            <span v-for="card in PICTURES[style].cards || 1" :key="card" class="flex items-start gap-1.5">
              <span v-if="PICTURES[style].avatar" class="size-3 shrink-0 rounded-full bg-muted-foreground/40" />
              <span class="flex-1 space-y-0.5">
                <span class="flex items-center gap-1">
                  <span class="h-1 w-1/3 rounded-full bg-muted-foreground/60" />
                  <span v-if="PICTURES[style].subjectBeside" class="h-1 w-1/4 rounded-full bg-muted-foreground/25" />
                  <span class="ml-auto h-1 w-2.5 rounded-full bg-muted-foreground/25" />
                </span>
                <span v-for="(line, index) in PICTURES[style].lines" :key="index" class="flex gap-0.5">
                  <span v-for="(bar, position) in line" :key="position" class="h-1 rounded-full" :class="bar" />
                </span>
              </span>
            </span>
          </span>
          <span class="flex-1">{{ t(CARD_STYLE_LABELS[style]) }}</span>
          <RadioGroupItem :id="`card-style-${style}`" :value="style" />
        </Label>
      </RadioGroup>

      <template v-else>
        <div class="px-3 py-1.5">
          <Label
            v-for="option in tableOptions"
            :key="option.label"
            class="flex cursor-pointer items-center justify-between gap-4 py-1.5 font-normal max-lg:min-h-11"
          >
            {{ option.label }}
            <Switch :checked="option.checked" @update:checked="option.set" />
          </Label>
        </div>

        <ConversationFieldPicker
          class="border-t border-border"
          :options="display.columnOptions.value"
          :shown="display.columns.value"
          :can-add="display.canAddColumn.value"
          @toggle="display.toggleColumn"
          @move="display.moveColumn"
          @reorder="display.setColumnOrder"
        />

        <div class="border-t border-border p-2">
          <Button type="button" variant="ghost" size="sm" class="w-full justify-start" @click="display.reset">
            <RotateCcw class="!size-3.5" aria-hidden="true" />{{ t('globals.messages.resetToDefault') }}
          </Button>
        </div>
      </template>
    </PopoverContent>
  </Popover>
</template>

<script setup>
// Only with a mouse, because touch screens can't hover.
const HIDDEN_UNTIL_HOVER =
  'can-hover:grid-cols-[0fr] can-hover:opacity-0 can-hover:group-hover/display:grid-cols-[1fr] can-hover:group-hover/display:opacity-100 can-hover:group-has-[:focus-visible]/display:grid-cols-[1fr] can-hover:group-has-[:focus-visible]/display:opacity-100'
const CARD_STYLE_LABELS = {
  default: 'globals.terms.default',
  compact: 'globals.terms.compact',
  detailed: 'globals.terms.detailed'
}
const LIGHT = 'bg-muted-foreground/25'
const DARK = 'bg-muted-foreground/60'
// The small picture of each card style. Every line under the title is a row of bars.
const PICTURES = {
  default: { avatar: true, lines: [[`w-3/4 ${LIGHT}`], [`w-full ${LIGHT}`]] },
  compact: { cards: 2, subjectBeside: true, lines: [[`w-full ${LIGHT}`]] },
  detailed: {
    avatar: true,
    lines: [[`w-3/4 ${LIGHT}`], [`w-full ${LIGHT}`], [`w-3 ${DARK}`, `w-3 ${DARK}`, `w-3 ${DARK}`]]
  }
}

import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { RotateCcw, Rows3, SlidersHorizontal, Table2 } from 'lucide-vue-next'
import { useIsMobile } from '@shared-ui/composables'
import { Button } from '@shared-ui/components/ui/button'
import { Label } from '@shared-ui/components/ui/label'
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { RadioGroup, RadioGroupItem } from '@shared-ui/components/ui/radio-group'
import { Switch } from '@shared-ui/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import ConversationFieldPicker from '@main/features/conversation/list/ConversationFieldPicker.vue'

const props = defineProps({
  // From useConversationListDisplay.
  display: { type: Object, required: true }
})

const { t } = useI18n()
const route = useRoute()
const isMobile = useIsMobile()
const isOpen = ref(false)
const layouts = computed(() => [
  { value: 'cards', label: t('globals.terms.card', 2), icon: Rows3 },
  { value: 'table', label: t('globals.terms.table'), icon: Table2 }
])

const tableOptions = computed(() => {
  const { compact, opensFullWidth, update } = props.display
  return [
    {
      label: t('globals.terms.compact'),
      checked: compact.value,
      set: (on) => update({ compact: on })
    },
    {
      label: t('conversation.list.openFullWidth'),
      checked: opensFullWidth.value,
      set: (on) => {
        update({ open_chat: on ? 'full' : 'beside' })
        // With a chat open the list hides, and this menu would jump to the corner of the window.
        if (on && route.params.uuid) isOpen.value = false
      }
    }
  ]
})
</script>
