<template>
  <div class="space-y-6">
    <div>
      <Label :for="`${formId}-name`">{{ $t('globals.terms.name') }}</Label>
      <Input
        :id="`${formId}-name`"
        type="text"
        :model-value="ticketForm.name"
        @update:model-value="ticketForm = { ...ticketForm, name: $event }"
        class="mt-1"
        maxlength="140"
        required
      />
    </div>

    <SwitchField
      :title="$t('globals.messages.askForSubject')"
      :description="$t('admin.portalForm.askSubject.description')"
      :checked="ticketForm.ask_subject"
      @update:checked="ticketForm = { ...ticketForm, ask_subject: $event }"
    />

    <div class="space-y-4">
      <h4 class="ui-heading">{{ $t('globals.terms.field', 2) }}</h4>

      <Draggable v-model="draggableFields" item-key="key" :animation="200" class="space-y-3">
        <template #item="{ element: field, index }">
          <div class="border rounded-lg p-4 space-y-4">
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div class="flex min-w-0 flex-1 items-center gap-3">
                <div class="shrink-0 cursor-move text-muted-foreground">
                  <GripVertical class="w-4 h-4" aria-hidden="true" />
                </div>
                <div class="min-w-0 [overflow-wrap:anywhere]">
                  <div class="font-medium">{{ field.label || $t('globals.terms.label') }}</div>
                  <div class="text-sm text-muted-foreground">
                    {{ field.type }} ·
                    {{
                      field.target === 'attribute'
                        ? $t('globals.messages.savedTo', { key: field.attribute_key })
                        : $t('globals.messages.addedToMessage')
                    }}
                  </div>
                </div>
              </div>
              <div class="ml-auto flex shrink-0 items-center">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  :aria-label="$t('globals.messages.moveUp')"
                  :disabled="index === 0"
                  @click="moveField(index, -1)"
                >
                  <ArrowUp class="w-4 h-4" aria-hidden="true" />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  :aria-label="$t('globals.messages.moveDown')"
                  :disabled="index === fields.length - 1"
                  @click="moveField(index, 1)"
                >
                  <ArrowDown class="w-4 h-4" aria-hidden="true" />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  :aria-label="$t('globals.messages.delete')"
                  @click="removeField(index)"
                >
                  <X class="w-4 h-4" aria-hidden="true" />
                </Button>
              </div>
            </div>

            <div class="grid gap-4 sm:grid-cols-2">
              <div>
                <Label :for="`${formId}-${field.key}-label`">{{ $t('globals.terms.label') }}</Label>
                <Input
                  :id="`${formId}-${field.key}-label`"
                  :model-value="field.label"
                  @update:model-value="updateField(index, { label: $event })"
                  class="mt-1"
                  maxlength="140"
                  required
                />
              </div>
              <div v-if="field.type !== 'checkbox'">
                <Label :for="`${formId}-${field.key}-placeholder`">{{
                  $t('globals.terms.placeholder')
                }}</Label>
                <Input
                  :id="`${formId}-${field.key}-placeholder`"
                  :model-value="field.placeholder"
                  @update:model-value="updateField(index, { placeholder: $event })"
                  class="mt-1"
                />
              </div>
              <div v-if="field.target === 'message'">
                <Label :for="`${formId}-${field.key}-type`">{{ $t('globals.terms.type') }}</Label>
                <Select :model-value="field.type" @update:model-value="setFieldType(index, $event)">
                  <SelectTrigger :id="`${formId}-${field.key}-type`" class="mt-1">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem v-for="type in FIELD_TYPES" :key="type" :value="type">
                        {{ type }}
                      </SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              <div v-if="field.type === 'select'" class="sm:col-span-2">
                <Label :for="`${formId}-${field.key}-options`">{{
                  $t('globals.messages.options')
                }}</Label>
                <TagsInput
                  :model-value="field.options || []"
                  :disabled="field.target === 'attribute'"
                  add-on-blur
                  @update:model-value="updateField(index, { options: $event })"
                  class="mt-1"
                >
                  <TagsInputItem v-for="option in field.options" :key="option" :value="option">
                    <TagsInputItemText />
                    <TagsInputItemDelete
                      type="button"
                      :aria-label="$t('globals.messages.delete')"
                    />
                  </TagsInputItem>
                  <TagsInputInput
                    :id="`${formId}-${field.key}-options`"
                    @keydown.enter="!$event.target.value && $event.preventDefault()"
                  />
                </TagsInput>
              </div>
            </div>

            <div v-if="field.type !== 'checkbox'" class="flex items-center space-x-2">
              <Checkbox
                :id="`${formId}-${field.key}-required`"
                :checked="field.required"
                @update:checked="updateField(index, { required: $event })"
              />
              <Label :for="`${formId}-${field.key}-required`">{{
                $t('globals.terms.required')
              }}</Label>
            </div>
          </div>
        </template>
      </Draggable>

      <Button type="button" variant="outline" size="sm" @click="addMessageField">
        <Plus class="w-4 h-4 mr-2" />
        {{ $t('globals.messages.addField') }}
      </Button>

      <div class="space-y-3">
        <h5 class="font-medium text-sm">{{ $t('globals.terms.conversationAttribute', 2) }}</h5>
        <p class="text-sm text-muted-foreground">
          {{ $t('admin.customAttributes.customerWritable.formHint') }}
        </p>
        <div class="grid gap-2 max-h-48 overflow-y-auto sm:grid-cols-2">
          <Button
            v-for="attr in availableAttributes"
            type="button"
            :key="attr.id"
            variant="outline"
            class="h-auto justify-start gap-2 p-2 text-left whitespace-normal"
            @click="addAttributeField(attr)"
          >
            <span class="min-w-0 flex-1 [overflow-wrap:anywhere]">
              <span class="block font-medium text-sm">{{ attr.name }}</span>
              <span class="block text-xs text-muted-foreground">{{ attr.data_type }}</span>
            </span>
            <Plus class="w-4 h-4 text-muted-foreground" aria-hidden="true" />
          </Button>
        </div>
      </div>
    </div>
  </div>
</template>

<script>
export const FIELD_TYPES = [
  'text',
  'textarea',
  'select',
  'checkbox',
  'number',
  'date',
  'email',
  'link'
]

const ATTRIBUTE_FIELD_TYPES = {
  text: 'text',
  number: 'number',
  checkbox: 'checkbox',
  date: 'date',
  link: 'link',
  list: 'select'
}
</script>

<script setup>
import { computed, onMounted, ref, useId } from 'vue'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Button } from '@shared-ui/components/ui/button'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import {
  TagsInput,
  TagsInputInput,
  TagsInputItem,
  TagsInputItemDelete,
  TagsInputItemText
} from '@shared-ui/components/ui/tags-input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Plus, X, GripVertical, ArrowUp, ArrowDown } from 'lucide-vue-next'
import Draggable from 'vuedraggable'
import api from '@/api'

const ticketForm = defineModel({
  default: () => ({ id: 0, name: '', ask_subject: true, fields: [] })
})

const attributes = ref([])
const formId = useId()

const fields = computed(() => ticketForm.value.fields || [])

const availableAttributes = computed(() => {
  const used = fields.value.filter((f) => f.target === 'attribute').map((f) => f.attribute_key)
  return attributes.value.filter((attr) => attr.customer_writable && !used.includes(attr.key))
})

const draggableFields = computed({
  get() {
    return ticketForm.value.fields || []
  },
  set(value) {
    ticketForm.value = { ...ticketForm.value, fields: value }
  }
})

// Skips keys already in use: a removed field must not free a key the next add would collide with.
const nextFieldKey = () => {
  const used = new Set(fields.value.map((f) => f.key))
  let n = fields.value.length + 1
  while (used.has(`field_${n}`)) n++
  return `field_${n}`
}

const updateField = (index, values) => {
  if (values.options) {
    values = {
      ...values,
      options: [...new Set(values.options.map((option) => option.trim()).filter(Boolean))]
    }
  }
  draggableFields.value = fields.value.map((field, i) =>
    i === index ? { ...field, ...values } : field
  )
}

const setFieldType = (index, type) => {
  const field = fields.value[index]
  updateField(index, {
    type,
    required: type === 'checkbox' ? false : field.required,
    options: field.options || []
  })
}

const moveField = (index, direction) => {
  const reordered = [...fields.value]
  const target = index + direction
  if (target < 0 || target >= reordered.length) return
  ;[reordered[index], reordered[target]] = [reordered[target], reordered[index]]
  draggableFields.value = reordered
}

const removeField = (index) => {
  draggableFields.value = fields.value.filter((_, i) => i !== index)
}

const addMessageField = () => {
  draggableFields.value = [
    ...fields.value,
    {
      key: nextFieldKey(),
      label: '',
      type: 'text',
      required: false,
      placeholder: '',
      options: [],
      target: 'message',
      attribute_key: ''
    }
  ]
}

const addAttributeField = (attr) => {
  draggableFields.value = [
    ...fields.value,
    {
      key: nextFieldKey(),
      label: attr.name,
      type: ATTRIBUTE_FIELD_TYPES[attr.data_type] || 'text',
      required: false,
      placeholder: '',
      options: attr.data_type === 'list' ? [...(attr.values || [])] : [],
      target: 'attribute',
      attribute_key: attr.key
    }
  ]
}

onMounted(async () => {
  try {
    const resp = await api.getCustomAttributes('conversation')
    attributes.value = resp.data.data || []
  } catch {
    attributes.value = []
  }
})
</script>
