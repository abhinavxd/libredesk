<template>
  <div class="space-y-6">
    <!-- Master Toggle -->
    <SwitchField
      :title="$t('admin.inbox.livechat.prechatForm.enabled')"
      :description="$t('admin.inbox.livechat.prechatForm.enabled.description')"
      :checked="prechatConfig.enabled"
      @update:checked="prechatConfig.enabled = $event"
    />

    <SwitchField
      v-if="prechatConfig.enabled"
      :title="$t('admin.inbox.livechat.prechatForm.handoffOnly')"
      :description="$t('admin.inbox.livechat.prechatForm.handoffOnly.description')"
      :checked="prechatConfig.handoff_only"
      @update:checked="prechatConfig.handoff_only = $event"
    />

    <Tabs v-if="prechatConfig.enabled" v-model="selectedAudience">
      <AdminToolbar>
        <template #left>
          <TabsList class="w-max justify-start">
            <TabsTrigger value="visitors">
              {{ $t('admin.inbox.livechat.userSettings.visitors') }}
            </TabsTrigger>
            <TabsTrigger value="users">
              {{ $t('globals.terms.users') }}
            </TabsTrigger>
          </TabsList>
        </template>
      </AdminToolbar>

      <div class="mt-4 space-y-6">
        <SwitchField
          :title="$t('admin.inbox.livechat.prechatForm.audienceEnabled')"
          :checked="audienceConfig.enabled"
          @update:checked="audienceConfig.enabled = $event"
        />

        <div v-if="audienceConfig.enabled" class="space-y-6">
          <div>
            <Label>
              {{ $t('admin.inbox.livechat.prechatForm.title') }}
            </Label>
            <Input
              type="text"
              v-model="audienceConfig.title"
              :placeholder="$t('placeholders.tellUsAboutYourself')"
              class="mt-1"
            />
          </div>

          <div class="space-y-4">
            <h4 class="ui-heading">
              {{ $t('admin.inbox.livechat.prechatForm.fields') }}
            </h4>

            <div class="space-y-3">
              <Draggable
                v-model="draggableFields"
                :item-key="
                  (field) => field.key || `field_${field.custom_attribute_id || 'unknown'}`
                "
                :animation="reducedMotion === 'reduce' ? 0 : 200"
                handle=".drag-handle"
                :force-fallback="true"
                fallback-on-body
                :fallback-tolerance="3"
                ghost-class="drag-ghost"
                class="space-y-3"
              >
                <template #item="{ element: field, index }">
                  <div :key="field.key || `field-${index}`" class="group/reorder border rounded-lg p-4 space-y-4">
                    <div class="flex items-center justify-between">
                      <div class="flex items-center space-x-3">
                        <div class="drag-handle cursor-move text-muted-foreground">
                          <GripVertical class="w-4 h-4" aria-hidden="true" />
                        </div>
                        <ReorderButtons
                          :index="index"
                          :length="draggableFields.length"
                          @move="moveField(index, $event)"
                        />
                        <div>
                          <div class="font-medium">{{ field.label }}</div>
                          <div class="text-sm text-muted-foreground">
                            {{ field.type }} ({{
                              field.is_default
                                ? $t('globals.terms.default')
                                : $t('globals.terms.custom')
                            }})
                          </div>
                        </div>
                      </div>
                      <div class="flex items-center space-x-2">
                        <Switch v-model:checked="field.enabled" />
                        <Button
                          v-if="!field.is_default"
                          type="button"
                          variant="ghost"
                          size="sm"
                          :aria-label="$t('globals.terms.remove')"
                          @click="removeField(index)"
                        >
                          <X class="w-4 h-4" aria-hidden="true" />
                        </Button>
                      </div>
                    </div>

                    <div v-if="field.enabled" class="space-y-4">
                      <div class="grid grid-cols-2 gap-4">
                        <div>
                          <Label>{{ $t('globals.terms.label') }}</Label>
                          <Input
                            v-model="field.label"
                            :placeholder="$t('placeholders.fieldLabel')"
                            class="mt-1"
                          />
                        </div>

                        <div>
                          <Label>
                            {{ $t('globals.terms.placeholder') }}
                          </Label>
                          <Input
                            v-model="field.placeholder"
                            :placeholder="$t('placeholders.fieldPlaceholder')"
                            class="mt-1"
                          />
                        </div>
                      </div>

                      <div v-if="field.type !== 'checkbox'" class="flex items-center space-x-2">
                        <Checkbox v-model:checked="field.required" />
                        <Label class="font-normal">{{ $t('globals.terms.required') }}</Label>
                      </div>
                    </div>
                  </div>
                </template>
              </Draggable>

              <div v-if="formFields.length === 0" class="text-center py-8 text-muted-foreground">
                {{ $t('admin.inbox.livechat.prechatForm.noFields') }}
              </div>
            </div>

            <div class="space-y-3">
              <h5 class="ui-subheading">
                {{ $t('admin.inbox.livechat.prechatForm.availableFields') }}
              </h5>
              <p class="text-sm text-muted-foreground">
                {{ $t('admin.customAttributes.customerWritable.formHint') }}
              </p>
              <div class="grid grid-cols-2 gap-2 max-h-48 overflow-y-auto">
                <Button
                  v-for="attr in availableCustomAttributes"
                  :key="attr.id"
                  type="button"
                  variant="outline"
                  class="h-auto justify-start gap-2 p-2 text-left"
                  @click="addCustomAttributeToForm(attr)"
                >
                  <span class="flex-1">
                    <span class="block font-medium text-sm">{{ attr.name }}</span>
                    <span class="block text-xs text-muted-foreground">{{ attr.data_type }}</span>
                  </span>
                  <Plus class="w-4 h-4 text-muted-foreground" aria-hidden="true" />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Tabs>
  </div>
</template>

<script>
export const getDefaultPrechatFields = () => [
  {
    key: 'name',
    type: 'text',
    label: 'Full name',
    placeholder: 'Enter your name',
    required: true,
    enabled: true,
    order: 1,
    is_default: true
  },
  {
    key: 'email',
    type: 'email',
    label: 'Email address',
    placeholder: 'your@email.com',
    required: true,
    enabled: true,
    order: 2,
    is_default: true
  },
  {
    key: 'phone',
    type: 'phone',
    label: 'Phone number',
    placeholder: '',
    required: false,
    enabled: false,
    order: 3,
    is_default: true
  }
]
</script>

<script setup>
import AdminToolbar from '@main/layouts/admin/AdminToolbar.vue'
import { usePreferredReducedMotion } from '@vueuse/core'
import { computed, onMounted, ref } from 'vue'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Button } from '@shared-ui/components/ui/button'
import { Switch } from '@shared-ui/components/ui/switch'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import ReorderButtons from '@shared-ui/components/ReorderButtons.vue'
import { Checkbox } from '@shared-ui/components/ui/checkbox'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import { Plus, X, GripVertical } from 'lucide-vue-next'
import Draggable from 'vuedraggable'
import api from '@/api'

const reducedMotion = usePreferredReducedMotion()

const prechatConfig = defineModel({
  default: () => ({
    enabled: false,
    handoff_only: false,
    title: '',
    fields: getDefaultPrechatFields(),
    visitors: {
      enabled: true,
      title: '',
      fields: getDefaultPrechatFields()
    },
    users: {
      enabled: true,
      title: '',
      fields: getDefaultPrechatFields()
    }
  })
})

const customAttributes = ref([])
const selectedAudience = ref('visitors')
const audienceConfig = computed(() => prechatConfig.value[selectedAudience.value])

const formFields = computed(() => {
  return audienceConfig.value.fields || []
})

const availableCustomAttributes = computed(() => {
  const usedIds = formFields.value
    .filter((field) => field.custom_attribute_id)
    .map((field) => field.custom_attribute_id)

  return customAttributes.value.filter(
    (attr) => attr.customer_writable && !usedIds.includes(attr.id)
  )
})

const draggableFields = computed({
  get() {
    return audienceConfig.value.fields || []
  },
  set(newValue) {
    const fieldsWithUpdatedOrder = newValue.map((field, index) => ({
      ...field,
      order: index + 1
    }))
    audienceConfig.value.fields = fieldsWithUpdatedOrder
  }
})

const moveField = (index, direction) => {
  const fields = [...draggableFields.value]
  const [field] = fields.splice(index, 1)
  fields.splice(index + direction, 0, field)
  draggableFields.value = fields
}

const removeField = (index) => {
  const fields = formFields.value.filter((_, i) => i !== index)
  audienceConfig.value.fields = fields
}

const addCustomAttributeToForm = (attribute) => {
  const newField = {
    key: attribute.key || `custom_attr_${attribute.id || Date.now()}`,
    type: attribute.data_type,
    label: attribute.name,
    placeholder: '',
    required: false,
    enabled: false,
    order: formFields.value.length + 1,
    is_default: false,
    custom_attribute_id: attribute.id
  }

  const fields = [...formFields.value, newField]
  audienceConfig.value.fields = fields
}

const fetchCustomAttributes = async () => {
  try {
    // Fetch both contact and conversation custom attributes
    const [contactAttrs, conversationAttrs] = await Promise.all([
      api.getCustomAttributes('contact'),
      api.getCustomAttributes('conversation')
    ])

    customAttributes.value = [
      ...(contactAttrs.data?.data || []),
      ...(conversationAttrs.data?.data || [])
    ]

    // Build lookup map for custom attributes
    const customAttrMap = new Map(customAttributes.value.map((attr) => [attr.id, attr]))

    for (const audience of ['visitors', 'users']) {
      prechatConfig.value[audience].fields = (prechatConfig.value[audience].fields || [])
        .filter(
          (field) =>
            field.is_default ||
            (field.custom_attribute_id && customAttrMap.has(field.custom_attribute_id))
        )
        .map((field) => {
          const attr = customAttrMap.get(field.custom_attribute_id)
          return attr ? { ...field, label: attr.name, type: attr.data_type } : field
        })
    }
  } catch (error) {
    console.error('Error fetching custom attributes:', error)
    customAttributes.value = []
  }
}

onMounted(() => {
  fetchCustomAttributes()
})
</script>
