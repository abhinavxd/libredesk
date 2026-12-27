<template>
  <SelectTag
    v-if="multiple"
    v-bind="$attrs"
    :model-value="modelValue"
    :items="items"
    :placeholder="placeholderText"
    :search="search"
  />
  <SelectComboBox
    v-else
    v-bind="$attrs"
    :model-value="modelValue"
    :items="items"
    :placeholder="placeholderText"
    :search="search"
    type="user"
  >
    <template v-if="$slots.trigger" #trigger="slotProps">
      <slot name="trigger" v-bind="slotProps" />
    </template>
  </SelectComboBox>
</template>

<script setup>
import { computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useUsersStore } from '@/stores/users'
import { useUserStore } from '@/stores/user'
import { useAppSettingsStore } from '@/stores/appSettings'
import SelectComboBox from '@/components/combobox/SelectCombobox.vue'
import { SelectTag } from '@shared-ui/components/ui/select'

defineOptions({ inheritAttrs: false })

const props = defineProps({
  modelValue: {
    type: [String, Number, Array],
    default: undefined
  },
  placeholder: {
    type: String,
    default: ''
  },
  multiple: {
    type: Boolean,
    default: false
  },
  includeNone: {
    type: Boolean,
    default: false
  },
  prependItems: {
    type: Array,
    default: () => []
  },
  excludeAiAssistants: {
    type: Boolean,
    default: false
  },
  currentUserFirst: {
    type: Boolean,
    default: false
  },
  blockAwayReassigning: {
    type: Boolean,
    default: false
  },
  includeDisabled: {
    type: Boolean,
    default: false
  }
})

const { t } = useI18n()
const usersStore = useUsersStore()
const userStore = useUserStore()
const appSettingsStore = useAppSettingsStore()

const placeholderText = computed(() => props.placeholder || t('placeholders.selectAgent'))

const isBlocking = computed(
  () =>
    props.blockAwayReassigning && appSettingsStore.settings['app.block_assign_away_reassigning'] === true
)

const markBlocked = (options) =>
  isBlocking.value
    ? options.map((option) =>
        option.availability_status === 'away_and_reassigning' ? { ...option, disabled: true } : option
      )
    : options

const withoutExcluded = (options) =>
  props.excludeAiAssistants ? options.filter((option) => option.type !== 'ai_assistant') : options

const search = computed(() => {
  const searchUsers = props.includeDisabled ? usersStore.searchUsers : usersStore.searchEnabledUsers
  return async (query) => markBlocked(withoutExcluded(await searchUsers(query)))
})

const items = computed(() => {
  let options = withoutExcluded(usersStore.options)
  if (!props.includeDisabled) {
    // A disabled agent that is already selected stays so its name still renders.
    const selected = [props.modelValue].flat().map(String)
    options = options.filter(
      (option) => usersStore.isEnabled(option) || selected.includes(String(option.value))
    )
  }
  options = markBlocked(options)
  if (props.currentUserFirst) {
    const isMe = (option) => String(option.value) === String(userStore.userID)
    const me = options.find(isMe)
    if (me) options = [me, ...options.filter((option) => !isMe(option))]
  }
  const prepended = props.includeNone
    ? [{ value: 'none', label: t('globals.terms.none') }, ...props.prependItems]
    : props.prependItems
  return [...prepended, ...options]
})

onMounted(usersStore.fetchUsers)

watch(
  () => props.modelValue,
  (value) => {
    const ids = Array.isArray(value) ? value : [value]
    usersStore.ensureUserIDs(ids)
  },
  { immediate: true }
)
</script>
