<template>
  <div class="rule-group box p-5">
    <div class="mb-5">
      <RadioGroup
        class="flex"
        :modelValue="ruleGroup.logical_op"
        @update:modelValue="handleGroupOperator"
      >
        <div class="flex items-center space-x-2">
          <RadioGroupItem value="OR" />
          <Label>
            <i18n-t keypath="admin.automation.matchBelow">
              <template #any_or_all
                ><b>{{ $t('admin.automation.any') }}</b></template
              >
            </i18n-t>
          </Label>
        </div>
        <div class="flex items-center space-x-2">
          <RadioGroupItem value="AND" />
          <Label>
            <i18n-t keypath="admin.automation.matchBelow">
              <template #any_or_all
                ><b>{{ $t('admin.automation.all') }}</b></template
              >
            </i18n-t>
          </Label>
        </div>
      </RadioGroup>
    </div>

    <div class="space-y-6">
      <div class="space-y-6">
        <div v-for="(rule, index) in ruleGroup.rules" :key="rule" class="space-y-6">
          <div v-if="index > 0">
            <hr class="border-t-2 border-dotted border-border" />
          </div>

          <!-- Field -->
          <div class="flex items-start gap-3" data-cy="automation-condition">
            <div class="condition-fields grid min-w-0 flex-1 gap-3">
              <Select
                :modelValue="fieldSelection(rule)"
                @update:modelValue="(value) => handleFieldChange(value, index)"
              >
                <SelectTrigger :class="FIELD_CLASS">
                  <SelectValue :placeholder="t('placeholders.selectField')" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectLabel v-if="!contactsOnly">{{
                      $t('globals.terms.conversation')
                    }}</SelectLabel>
                    <SelectItem
                      v-for="(field, key) in currentFilters"
                      :key="key"
                      :value="`conversation:${key}`"
                    >
                      {{ field.label }}
                    </SelectItem>
                    <template
                      v-if="!contactsOnly && Object.keys(conversationCustomAttributes).length"
                    >
                      <SelectLabel>{{
                        $t('globals.terms.conversationCustomAttribute', 2)
                      }}</SelectLabel>
                      <SelectItem
                        v-for="(field, key) in conversationCustomAttributes"
                        :key="`conversation_custom_attribute:${key}`"
                        :value="`conversation_custom_attribute:${key}`"
                      >
                        {{ field.label }}
                      </SelectItem>
                    </template>
                    <SelectLabel v-if="hasContactCustomAttributes">{{
                      $t('globals.terms.contact')
                    }}</SelectLabel>
                    <SelectItem
                      v-for="(field, key) in contactCustomAttributes"
                      :key="`contact_custom_attribute:${key}`"
                      :value="`contact_custom_attribute:${key}`"
                    >
                      {{ field.label }}
                    </SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>

              <Select
                v-model="rule.operator"
                @update:modelValue="(value) => handleOperatorChange(value, index)"
              >
                <SelectTrigger :class="FIELD_CLASS">
                  <SelectValue :placeholder="t('placeholders.selectOperator')" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem
                      v-for="(op, key) in getFieldOperators(rule.field, rule.field_type)"
                      :key="key"
                      :value="op"
                    >
                      {{ operatorLabel(op, t, { multiple: true }) }}
                    </SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>

              <div v-if="showInput(index)" :class="FIELD_CLASS">
                <SelectTagCombobox
                  v-if="inputType(index) === 'multi-select'"
                  multiple
                  :modelValue="tagValues(rule.value)"
                  @update:modelValue="(value) => handleValueChange(value, index)"
                />
                <Input
                  type="text"
                  :placeholder="t('actions.setValue')"
                  v-if="inputType(index) === 'text'"
                  v-model="rule.value"
                  @update:modelValue="(value) => handleValueChange(value, index)"
                  @keydown.enter.prevent
                />

                <Input
                  type="number"
                  step="any"
                  :aria-label="t('actions.setValue')"
                  :placeholder="t('actions.setValue')"
                  v-if="inputType(index) === 'number'"
                  v-model="rule.value"
                  @update:modelValue="(value) => handleValueChange(value, index)"
                  @keydown.enter.prevent
                />

                <div v-if="inputType(index) === 'duration'">
                  <Input
                    type="text"
                    :aria-label="t('actions.setValue')"
                    :placeholder="t('actions.setValue')"
                    v-model="rule.value"
                    @update:modelValue="(value) => handleValueChange(value, index)"
                    @keydown.enter.prevent
                  />
                  <p class="text-xs text-muted-foreground mt-1">
                    {{ $t('globals.messages.golangDurationHoursMinutes') }}
                  </p>
                </div>

                <div v-if="inputType(index) === 'select'">
                  <SelectAgentCombobox
                    v-if="getFieldEntity(rule.field, rule.field_type) === 'agent'"
                    v-model="rule.value"
                    @select="handleValueChange($event, index)"
                  />
                  <SelectTeamCombobox
                    v-else-if="getFieldEntity(rule.field, rule.field_type) === 'team'"
                    v-model="rule.value"
                    @select="handleValueChange($event, index)"
                  />
                  <SelectComboBox
                    v-else
                    v-model="rule.value"
                    :items="getFieldOptions(rule.field, rule.field_type)"
                    @select="handleValueChange($event, index)"
                  />
                </div>

                <div v-if="inputType(index) === 'tag'">
                  <TagsInput
                    :defaultValue="fieldValueAsArray(rule.value)"
                    @update:modelValue="(value) => handleValueChange(value, index)"
                    :addOnBlur="true"
                    :addOnTab="true"
                    :addOnPaste="true"
                  >
                    <TagsInputItem
                      v-for="item in fieldValueAsArray(rule.value)"
                      :key="item"
                      :value="item"
                    >
                      <TagsInputItemText />
                      <TagsInputItemDelete type="button" />
                    </TagsInputItem>
                    <TagsInputInput :placeholder="t('placeholders.selectValue')" />
                  </TagsInput>
                  <p class="text-xs text-muted-foreground mt-1">
                    {{ $t('globals.messages.pressEnterToSelectAValue') }}
                  </p>
                </div>

                <Input
                  type="date"
                  :placeholder="t('actions.setValue')"
                  v-if="inputType(index) === 'date'"
                  v-model="rule.value"
                  @update:modelValue="(value) => handleValueChange(value, index)"
                  @keydown.enter.prevent
                />

                <Select
                  v-model="rule.value"
                  @update:modelValue="(value) => handleValueChange(value, index)"
                  v-if="inputType(index) === 'boolean'"
                >
                  <SelectTrigger>
                    <SelectValue :placeholder="t('placeholders.selectValue')" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="true">{{ $t('globals.messages.true') }}</SelectItem>
                      <SelectItem value="false">{{ $t('globals.messages.false') }}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
            </div>

            <!-- Remove condition -->
            <CloseButton :onClose="() => removeCondition(index)" />
          </div>

          <div v-if="showCaseSensitive(index)" class="flex items-center space-x-2">
            <Checkbox
              id="terms"
              :checked="!!rule.case_sensitive_match"
              @update:checked="(value) => handleCaseSensitiveCheck(value, index)"
            />
            <label for="terms"> {{ $t('globals.messages.caseSensitiveMatch') }} </label>
          </div>
        </div>
      </div>
      <div>
        <Button type="button" variant="outline" size="sm" @click.prevent="addCondition">
          {{ $t('actions.addCondition') }}
        </Button>
      </div>
    </div>
  </div>
</template>

<script setup>
const FIELD_CLASS = 'min-w-0 w-full'

import { toRefs, computed, watch } from 'vue'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { RadioGroup, RadioGroupItem } from '@shared-ui/components/ui/radio-group'
import { Button } from '@shared-ui/components/ui/button'
import CloseButton from '@main/components/button/CloseButton.vue'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import {
  TagsInput,
  TagsInputInput,
  TagsInputItem,
  TagsInputItemDelete,
  TagsInputItemText
} from '@shared-ui/components/ui/tags-input'
import { Label } from '@shared-ui/components/ui/label'
import { Input } from '@shared-ui/components/ui/input'
import { useI18n } from 'vue-i18n'
import { useConversationFilters } from '@/composables/useConversationFilters'
import SelectComboBox from '@main/components/combobox/SelectCombobox.vue'
import SelectAgentCombobox from '@main/components/combobox/SelectAgentCombobox.vue'
import SelectTeamCombobox from '@main/components/combobox/SelectTeamCombobox.vue'
import SelectTagCombobox from '@main/components/combobox/SelectTagCombobox.vue'
import { operatorLabel } from '@/constants/filterConfig'

const props = defineProps({
  contactsOnly: { type: Boolean, default: false },
  ruleGroup: {
    type: Object,
    required: true
  },
  groupIndex: {
    type: Number,
    required: true
  },
  type: {
    type: String,
    required: true
  }
})

const fieldTypeConstants = {
  conversation: 'conversation',
  contact_custom_attribute: 'contact_custom_attribute',
  conversation_custom_attribute: 'conversation_custom_attribute'
}
const {
  conversationFilters,
  newConversationFilters,
  contactCustomAttributes,
  conversationCustomAttributes
} = useConversationFilters()
const hasContactCustomAttributes = computed(
  () => Object.keys(contactCustomAttributes.value).length > 0
)
const { ruleGroup } = toRefs(props)
const emit = defineEmits(['update-group', 'add-condition', 'remove-condition'])
const { t } = useI18n()

// Computed property to get the correct filters based on type
const currentFilters = computed(() => {
  if (props.contactsOnly) return {}
  if (props.type === 'new_conversation') return newConversationFilters.value
  if (props.type === 'conversation_update') return conversationFilters.value
  // previous_* values only exist on conversation update events.
  const filters = { ...conversationFilters.value }
  for (const key of Object.keys(filters)) {
    if (key.startsWith('previous_')) delete filters[key]
  }
  return filters
})

// Watch for type change and reset the rules as the fields will change
watch(
  () => props.type,
  (newType, oldType) => {
    // Make sure types have values and they are different.
    if (newType !== oldType && newType && oldType) {
      ruleGroup.value.rules = []
      emitUpdate()
    }
  }
)

const handleGroupOperator = (value) => {
  ruleGroup.value.logical_op = value
  emitUpdate()
}

const handleFieldChange = (value, ruleIndex) => {
  const separator = value.indexOf(':')
  const fieldType = value.slice(0, separator)
  const field = value.slice(separator + 1)

  ruleGroup.value.rules[ruleIndex].operator = ''
  ruleGroup.value.rules[ruleIndex].value = ''
  ruleGroup.value.rules[ruleIndex].case_sensitive_match = false
  ruleGroup.value.rules[ruleIndex].field = field
  ruleGroup.value.rules[ruleIndex].field_type = fieldType
  emitUpdate()
}

const handleOperatorChange = (value, ruleIndex) => {
  // Every operator stores its value as a comma separated string, multi-value ones included.
  ruleGroup.value.rules[ruleIndex].value = ''
  ruleGroup.value.rules[ruleIndex].operator = value
  emitUpdate()
}

const handleValueChange = (value, ruleIndex) => {
  // Get value from object if it's an object.
  const val = typeof value === 'object' && !Array.isArray(value) ? value.value : value

  // Fetch the rule.
  const rule = ruleGroup.value.rules[ruleIndex]

  if (rule.field === 'tags' && (rule.field_type || 'conversation') === 'conversation') {
    rule.value = JSON.stringify(val || [])
    emitUpdate()
    return
  }

  // Array values are stored as comma separated string.
  rule.value = ['contains', 'not contains'].includes(rule.operator)
    ? Array.isArray(val)
      ? val.join(',')
      : val
    : String(val)

  emitUpdate()
}

const fieldValueAsArray = (value) => {
  return Array.isArray(value) ? value : value ? value.split(',') : []
}

const fieldSelection = (rule) =>
  rule.field ? `${rule.field_type || 'conversation'}:${rule.field}` : ''

const tagValues = (value) => {
  if (!value) return []
  try {
    const tags = JSON.parse(value)
    return Array.isArray(tags) ? tags : []
  } catch {
    return []
  }
}

const fieldConfig = (field, fieldType) => {
  if (fieldType === fieldTypeConstants.contact_custom_attribute)
    return contactCustomAttributes.value[field]
  if (fieldType === fieldTypeConstants.conversation_custom_attribute)
    return conversationCustomAttributes.value[field]
  return currentFilters.value[field]
}

const handleCaseSensitiveCheck = (value, ruleIndex) => {
  ruleGroup.value.rules[ruleIndex].case_sensitive_match = value
  emitUpdate()
}

const removeCondition = (index) => {
  emit('remove-condition', props.groupIndex, index)
}

const addCondition = () => {
  emit('add-condition', props.groupIndex)
}

const emitUpdate = () => {
  emit('update-group', ruleGroup, props.groupIndex)
}

const getFieldOperators = (field, fieldType) => {
  return fieldConfig(field, fieldType)?.operators || []
}

const getFieldEntity = (field, fieldType) => {
  if ((fieldType || fieldTypeConstants.conversation) !== fieldTypeConstants.conversation) return ''
  return currentFilters.value[field]?.entity || ''
}

const getFieldOptions = (field, fieldType) => {
  return fieldConfig(field, fieldType)?.options || []
}

const inputType = (index) => {
  const field = ruleGroup.value.rules[index]?.field
  const operator = ruleGroup.value.rules[index]?.operator
  const fieldType = ruleGroup.value.rules[index]?.field_type
  if (field === 'tags' && (fieldType || 'conversation') === 'conversation') return 'multi-select'
  if (['contains', 'not contains'].includes(operator)) return 'tag'
  return fieldConfig(field, fieldType)?.type || ''
}

const showInput = (index) => {
  const operator = ruleGroup.value.rules[index]?.operator
  return !['set', 'not set'].includes(operator)
}

const showCaseSensitive = (index) => {
  const rule = ruleGroup.value.rules[index]
  const field = fieldConfig(rule?.field, rule?.field_type)
  return field?.allowCaseSensitive === true
}
</script>

<style scoped>
.rule-group {
  container-type: inline-size;
}

@container (min-width: 36rem) {
  .condition-fields {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
</style>
