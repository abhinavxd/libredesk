<template>
  <table
    class="w-full table-fixed border-separate border-spacing-0 text-sm [&_td]:border-b [&_th]:border-b"
    :style="{ minWidth: `${tableWidth}px` }"
    :aria-busy="loading"
  >
    <TableHeader>
      <tr>
        <TableHead
          scope="col"
          :class="[HEAD_CLASS, 'left-0 z-30 pl-3']"
          :style="{ width: `${CONTACT_COLUMN_WIDTH}px` }"
        >
          <div class="flex items-center gap-2">
            <span v-if="canBulkAct" class="flex w-7 shrink-0 justify-center">
              <Checkbox
                :checked="conversationStore.allSelected"
                :aria-label="t('conversation.bulkActions.selectAll')"
                @update:checked="toggleSelectAll"
              />
            </span>
            {{ t('globals.terms.contact') }}
          </div>
        </TableHead>
        <TableHead
          v-for="(column, index) in columns"
          :key="column.key"
          scope="col"
          :class="[HEAD_CLASS, 'z-20', { 'bg-accent': dropKey === column.key }]"
          :style="{ width: column.grows && resizing?.key !== column.key ? 'auto' : `${widthOf(column)}px` }"
          :aria-sort="ariaSort(column)"
          @dragover.prevent="dropKey = dragKey && column.key"
          @drop.prevent="dropOn(column.key)"
        >
          <DropdownMenu>
            <DropdownMenuTrigger as-child>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                class="-ml-2 max-w-full gap-1 text-xs text-muted-foreground"
                :class="{ 'text-foreground': ariaSort(column) }"
                draggable="true"
                @dragstart="startDrag($event, column.key)"
                @dragend="endDrag"
              >
                <span class="truncate">{{ column.label }}</span>
                <ArrowUp v-if="ariaSort(column) === 'ascending'" class="!size-3" aria-hidden="true" />
                <ArrowDown v-else-if="ariaSort(column) === 'descending'" class="!size-3" aria-hidden="true" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start">
              <template v-if="column.asc || column.desc">
                <DropdownMenuItem
                  v-for="sort in sortsOf(column)"
                  :key="sort.name"
                  @click="conversationStore.setListSortField(sort.name)"
                >
                  <component :is="sort.icon" class="mr-2 size-4" aria-hidden="true" />
                  {{ t(conversationStore.sortFieldI18nKeys[sort.name]) }}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
              </template>
              <DropdownMenuItem :disabled="index === 0" @click="emit('move', column.key, -1)">
                <ArrowLeft class="mr-2 size-4" aria-hidden="true" />
                {{ t('globals.messages.moveLeft') }}
              </DropdownMenuItem>
              <DropdownMenuItem
                :disabled="index === columns.length - 1"
                @click="emit('move', column.key, 1)"
              >
                <ArrowRight class="mr-2 size-4" aria-hidden="true" />
                {{ t('globals.messages.moveRight') }}
              </DropdownMenuItem>
              <DropdownMenuItem @click="emit('hide', column.key)">
                <EyeOff class="mr-2 size-4" aria-hidden="true" />
                {{ t('globals.messages.hideColumn') }}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
          <!-- The before element widens the area that can be grabbed. -->
          <span
            class="absolute inset-y-2 right-0 w-1.5 cursor-col-resize touch-none border-r before:absolute before:-inset-y-2 before:-left-2 before:right-0 can-hover:hover:border-foreground"
            :class="resizing?.key === column.key ? 'border-foreground' : 'border-border'"
            aria-hidden="true"
            @pointerdown.prevent="startResize($event, column)"
            @pointermove="resizeTo"
            @pointerup="finishResize"
            @pointercancel="resizing = null"
          />
        </TableHead>
        <!-- Takes the spare width when no column grows. -->
        <th
          :class="[HEAD_CLASS, 'z-20 p-0']"
          :style="{ width: columns.some((column) => column.grows && resizing?.key !== column.key) ? '0' : 'auto' }"
          aria-hidden="true"
        />
      </tr>
    </TableHeader>

    <TableBody v-if="loading">
      <TableRow v-for="row in 12" :key="row" class="hover:bg-transparent">
        <TableCell v-for="column in columns.length + 1" :key="column" class="px-3" :class="compact ? 'h-9 py-1' : 'h-12 py-2'">
          <Skeleton class="h-4 w-3/4" />
        </TableCell>
        <TableCell class="p-0" />
      </TableRow>
    </TableBody>
    <TableBody v-else>
      <ConversationTableRow
        v-for="conversation in conversations"
        :key="conversation.uuid"
        :conversation="conversation"
        :columns="columns"
        :compact="compact"
      />
    </TableBody>
  </table>
</template>

<script setup>
const HEAD_CLASS = 'sticky top-0 h-10 bg-background px-3 text-xs whitespace-nowrap'

import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, EyeOff } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { Skeleton } from '@shared-ui/components/ui/skeleton'
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from '@shared-ui/components/ui/table'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import ConversationTableRow from '@main/features/conversation/list/ConversationTableRow.vue'
import { useConversationStore } from '@main/stores/conversation'
import { useBulkActionPermissions } from '@main/composables/useBulkActionPermissions'
import {
  CONTACT_COLUMN_WIDTH,
  MAX_COLUMN_WIDTH,
  MIN_COLUMN_WIDTH
} from '@main/features/conversation/list/listFields'

const props = defineProps({
  conversations: { type: Array, required: true },
  columns: { type: Array, required: true },
  compact: { type: Boolean, default: false },
  loading: { type: Boolean, default: false }
})
const emit = defineEmits(['move', 'reorder', 'hide', 'resize'])

const { t } = useI18n()
const conversationStore = useConversationStore()
const { canBulkAct } = useBulkActionPermissions()

const toggleSelectAll = () => {
  if (conversationStore.allSelected) conversationStore.clearSelection()
  else conversationStore.selectAll()
}

const sortsOf = (column) =>
  [
    { name: column.desc, icon: ArrowDown },
    { name: column.asc, icon: ArrowUp }
  ].filter((sort) => sort.name)

const ariaSort = (column) => {
  const current = conversationStore.conversations.sortField
  if (column.asc === current) return 'ascending'
  if (column.desc === current) return 'descending'
  return undefined
}

// The width follows the pointer here and is saved once, when the pointer is released.
const resizing = ref(null)
const widthOf = (column) =>
  resizing.value?.key === column.key ? resizing.value.width : column.width
const tableWidth = computed(() =>
  props.columns.reduce((total, column) => total + widthOf(column), CONTACT_COLUMN_WIDTH)
)
const startResize = (event, column) => {
  event.target.setPointerCapture(event.pointerId)
  const width = event.target.parentElement.offsetWidth
  resizing.value = { key: column.key, startX: event.clientX, startWidth: width, width }
}
const resizeTo = (event) => {
  if (!resizing.value) return
  const width = Math.round(resizing.value.startWidth + event.clientX - resizing.value.startX)
  resizing.value.moved = true
  resizing.value.width = Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, width))
}
const finishResize = () => {
  if (!resizing.value) return
  if (resizing.value.moved) emit('resize', resizing.value.key, resizing.value.width)
  resizing.value = null
}

const dragKey = ref('')
const dropKey = ref('')
const startDrag = (event, key) => {
  dragKey.value = key
  event.dataTransfer.effectAllowed = 'move'
  event.dataTransfer.setData('text/plain', key)
}
const endDrag = () => {
  dragKey.value = ''
  dropKey.value = ''
}
const dropOn = (key) => {
  if (dragKey.value && dragKey.value !== key) {
    const keys = props.columns.map((column) => column.key)
    const to = keys.indexOf(key)
    keys.splice(keys.indexOf(dragKey.value), 1)
    keys.splice(to, 0, dragKey.value)
    emit('reorder', keys)
  }
  endDrag()
}
</script>
