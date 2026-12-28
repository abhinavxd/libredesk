import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useIsMobile } from '@shared-ui/composables'
import { useUserStore } from '@main/stores/user'
import { useCustomAttributeStore } from '@main/stores/customAttributes'
import { CARD_TEMPLATES, CUSTOM_CARD } from '@main/features/conversation/list/cardTemplates'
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
  const attributeStore = useCustomAttributeStore()

  const saved = computed(() => userStore.listDisplay)
  const update = (changes) => userStore.setListDisplay({ ...saved.value, ...changes })
  // Resets the table and keeps how cards look.
  const reset = () => {
    const { layout, card_style, card } = saved.value
    userStore.setListDisplay({ layout, card_style, card })
  }

  const layout = computed(() => saved.value.layout || 'cards')
  const isTable = computed(() => layout.value === 'table' && !isMobile.value)
  const opensFullWidth = computed(() => isTable.value && saved.value.open_chat === 'full')
  const compact = computed(() => saved.value.compact === true)
  const setLayout = (value) => {
    update({ layout: value })
    // A full width chat hides the table, so the chat closes to show it.
    if (opensFullWidth.value && route.params.uuid) {
      router.push({ name: String(route.name).replace(/-conversation$/, ''), params: { ...route.params, uuid: undefined } })
    }
  }

  const fields = computed(() => [
    ...LIST_FIELDS.map((field) => ({ ...field, label: t(field.labelKey, field.plural ? 2 : 1) })),
    ...attributeFields(attributeStore.attributes)
  ])
  const columnOptions = computed(() => fields.value.filter((field) => field.width))

  const cardStyle = computed(() => saved.value.card_style || 'default')
  const hasCustomCard = computed(() => Boolean(saved.value.card))
  const card = computed(() =>
    cardStyle.value === CUSTOM_CARD ? saved.value.card : CARD_TEMPLATES[cardStyle.value]
  )
  // Any change goes to the agent's own card, so the templates always stay as they are.
  const updateCard = (changes) =>
    update({ card_style: CUSTOM_CARD, card: { ...card.value, ...changes } })
  const startCardFrom = (template) => updateCard(CARD_TEMPLATES[template])
  const openCustomCard = () => {
    if (hasCustomCard.value) update({ card_style: CUSTOM_CARD })
  }

  // The channel icon shows once, so its field is skipped here and stays saved.
  const inPicture = (field) => field.key === 'channel' && card.value.picture === 'channel'
  const cardFieldOptions = (place) =>
    fields.value.filter(
      (field) => !field.onCard && !inPicture(field) && (place === 'bottom' || field.mark)
    )
  // A field whose attribute was deleted is skipped here and stays saved.
  const cardFields = (place) =>
    card.value[place].flatMap(
      (key) => fields.value.find((field) => field.key === key && !inPicture(field)) || []
    )
  // A field has one place on the card, so adding it here takes it out of the other place.
  const setCardFields = (place, keys) => {
    const other = place === 'top' ? 'bottom' : 'top'
    updateCard({ [place]: keys, [other]: card.value[other].filter((key) => !keys.includes(key)) })
  }
  // `keys` holds the visible fields. Saved ones that are not visible stay at the end.
  const setCardFieldOrder = (place, keys) =>
    setCardFields(place, [...keys, ...card.value[place].filter((key) => !keys.includes(key))])
  const canAddCardField = computed(
    () => card.value.top.length + card.value.bottom.length < MAX_COLUMNS
  )
  const toggleCardField = (place, key) => {
    const keys = card.value[place]
    setCardFields(place, keys.includes(key) ? keys.filter((other) => other !== key) : [...keys, key])
  }
  const moveCardField = (place, key, step) =>
    setCardFieldOrder(place, moved(cardFields(place).map((field) => field.key), key, step))

  const savedColumns = computed(
    () => saved.value.columns || DEFAULT_COLUMNS.map((key) => ({ key }))
  )
  // A column whose attribute was deleted has no field, so it is skipped here and stays saved.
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
    compact,
    cardStyle,
    card,
    hasCustomCard,
    updateCard,
    startCardFrom,
    openCustomCard,
    cardFields,
    cardFieldOptions,
    canAddCardField,
    setCardFieldOrder,
    toggleCardField,
    moveCardField,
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
