// What each card style shows, apart from what every card has. Compact puts the subject beside the name.
const CARD_STYLES = {
  default: { picture: true, subject: true },
  compact: { compact: true },
  detailed: { picture: true, subject: true, tags: true }
}

import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useIsMobile } from '@shared-ui/composables'
import { CONVERSATION_LIST_TYPE } from '@main/constants/conversation'
import { useConversationStore } from '@main/stores/conversation'
import { useInboxStore } from '@main/stores/inbox'
import { useUserStore } from '@main/stores/user'
import { useCustomAttributeStore } from '@main/stores/customAttributes'
import {
  DEFAULT_COLUMNS,
  LIST_FIELDS,
  MAX_COLUMNS,
  attributeFields
} from '@main/features/conversation/list/listFields'

const moved = (keys, key, step) => {
  const next = keys.filter((other) => other !== key)
  next.splice(keys.indexOf(key) + step, 0, key)
  return next
}

// Reads the agent's saved list display over the defaults, and saves changes to it.
export function useConversationListDisplay() {
  const { t } = useI18n()
  const route = useRoute()
  const router = useRouter()
  const isMobile = useIsMobile()
  const userStore = useUserStore()
  const conversationStore = useConversationStore()
  const inboxStore = useInboxStore()
  const attributeStore = useCustomAttributeStore()

  const saved = computed(() => userStore.listDisplay)
  const update = userStore.updateListDisplay
  const defaultColumns = () => DEFAULT_COLUMNS.map((key) => ({ key }))
  const reset = () => update({ compact: false, open_chat: 'beside', columns: defaultColumns() })

  const layout = computed(() => saved.value.layout || 'cards')
  const isTable = computed(() => layout.value === 'table' && !isMobile.value)
  const opensFullWidth = computed(() => isTable.value && saved.value.open_chat === 'full')
  const isInbox = computed(() => route.path.startsWith('/inboxes/') && route.name !== 'search')
  const showsList = computed(() => {
    if (!isInbox.value) return false
    if (!route.params.uuid) return true
    return !isMobile.value && !opensFullWidth.value
  })
  const compact = computed(() => saved.value.compact === true)
  const cardStyles = Object.keys(CARD_STYLES)
  const cardStyle = computed(() =>
    cardStyles.includes(saved.value.card_style) ? saved.value.card_style : 'default'
  )
  const card = computed(() => ({
    ...CARD_STYLES[cardStyle.value],
    // Every chat in My Inbox has the same assignee.
    assignee: conversationStore.conversations.listType !== CONVERSATION_LIST_TYPE.ASSIGNED,
    // The icon's tooltip identifies the inbox even when two use the same channel.
    channel: inboxStore.inboxes.length > 1
  }))
  const setLayout = (value) => {
    update({ layout: value })
    // A full width chat hides the table, so the chat closes to show it.
    if (opensFullWidth.value && route.params.uuid) {
      router.push({ name: String(route.name).replace(/-conversation$/, ''), params: { ...route.params, uuid: undefined } })
    }
  }

  const columnOptions = computed(() => [
    ...LIST_FIELDS.map((field) => ({ ...field, label: t(field.labelKey, field.plural ? 2 : 1) })),
    ...attributeFields(attributeStore.attributes)
  ])

  // Only a successful load distinguishes deleted attributes from ones still loading.
  const savedColumns = computed(() => {
    const columns = saved.value.columns || defaultColumns()
    if (!attributeStore.hasFetched) return columns
    return columns.filter(column => columnOptions.value.some(field => field.key === column.key))
  })
  const columns = computed(() =>
    savedColumns.value.flatMap((column) => {
      const field = columnOptions.value.find((option) => option.key === column.key)
      if (!field) return []
      // The subject takes the spare width of the table until the agent sets its width.
      const grows = field.key === 'subject' && !column.width
      return [{ ...field, width: column.width || field.width, grows }]
    })
  )

  const setColumns = (next) => update({ columns: next })
  // `keys` holds the visible columns. Saved ones that are not visible stay at the end.
  const setColumnOrder = (keys) =>
    setColumns([
      ...keys.map((key) => savedColumns.value.find((column) => column.key === key) || { key }),
      ...savedColumns.value.filter((column) => !keys.includes(column.key))
    ])
  const canAddColumn = computed(() => savedColumns.value.length < MAX_COLUMNS)
  const toggleColumn = (key) => {
    const shown = savedColumns.value.some((column) => column.key === key)
    setColumns(
      shown
        ? savedColumns.value.filter((column) => column.key !== key)
        : [...savedColumns.value, { key }]
    )
  }
  const moveColumn = (key, step) => {
    setColumnOrder(moved(columns.value.map((column) => column.key), key, step))
  }
  const resizeColumn = (key, width) =>
    setColumns(
      savedColumns.value.map((column) => (column.key === key ? { ...column, width } : column))
    )

  return {
    layout,
    setLayout,
    isTable,
    opensFullWidth,
    isInbox,
    showsList,
    compact,
    cardStyles,
    cardStyle,
    card,
    columns,
    columnOptions,
    canAddColumn,
    update,
    reset,
    setColumnOrder,
    toggleColumn,
    moveColumn,
    resizeColumn
  }
}
