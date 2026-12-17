<template>
  <Spinner v-if="formLoading"></Spinner>
  <form @submit="onSubmit" class="space-y-6 w-full" :class="{ 'opacity-50': formLoading }">
    <FormField v-slot="{ componentField }" name="name">
      <FormItem>
        <FormLabel>{{ t('globals.terms.name') }} </FormLabel>
        <FormControl>
          <Input type="text" placeholder="" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField }" name="message_content">
      <FormItem>
        <div class="flex items-center gap-1">
          <FormLabel>{{ t('admin.macro.messageContent') }}</FormLabel>
          <MessageVariablesHelp />
        </div>
        <FormControl>
          <div class="box p-2 h-96 min-h-96">
            <Editor
              v-model:htmlContent="componentField.modelValue"
              @update:htmlContent="(value) => componentField.onChange(value)"
              :placeholder="t('editor.newLine')"
            />
          </div>
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField
      v-slot="{ componentField }"
      name="actions"
      :validate-on-blur="false"
      :validate-on-change="false"
    >
      <FormItem>
        <FormLabel>
          {{ t('globals.terms.action', 2) }} ({{ t('globals.terms.optional', 1) }})
        </FormLabel>
        <FormControl>
          <ActionBuilder
            v-model:actions="componentField.modelValue"
            :config="actionConfig"
            @update:actions="(value) => componentField.onChange(value)"
          />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormGrid>
      <FormField v-slot="{ componentField, handleChange }" name="visible_when">
        <FormItem>
          <FormLabel>{{ t('globals.messages.visibleWhen') }}</FormLabel>
          <FormControl>
            <SelectTag
              :items="[
                { label: t('globals.messages.replying'), value: 'replying' },
                {
                  label: t('actions.startingConversation'),
                  value: 'starting_conversation'
                },
                {
                  label: t('actions.addingPrivateNotes'),
                  value: 'adding_private_note'
                }
              ]"
              v-model="componentField.modelValue"
              @update:modelValue="handleChange"
            />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField
        v-slot="{ componentField }"
        name="visibility"
        :validate-on-blur="false"
        :validate-on-change="false"
        :validate-on-input="false"
        :validate-on-mount="false"
        :validate-on-model-update="false"
      >
        <FormItem>
          <FormLabel>{{ t('globals.terms.visibility') }}</FormLabel>
          <FormControl>
            <Select v-bind="componentField">
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">{{ t('sharedView.allAgents') }}</SelectItem>
                  <SelectItem value="team">{{ t('globals.terms.team') }}</SelectItem>
                  <SelectItem value="user">{{ t('globals.terms.agent') }}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField
        v-if="form.values.visibility === 'team'"
        v-slot="{ componentField }"
        name="team_id"
      >
        <FormItem>
          <FormLabel>{{ t('globals.terms.team') }}</FormLabel>
          <FormControl>
            <SelectTeamCombobox v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField
        v-if="form.values.visibility === 'user'"
        v-slot="{ componentField }"
        name="user_id"
      >
        <FormItem>
          <FormLabel>{{ t('globals.terms.agent') }}</FormLabel>
          <FormControl>
            <SelectAgentCombobox v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>
    </FormGrid>
    <Button type="submit" :isLoading="isLoading">{{ submitLabel }}</Button>
  </form>
</template>

<script setup>
import MessageVariablesHelp from '@main/components/editor/MessageVariablesHelp.vue'
import FormGrid from '@shared-ui/components/FormGrid.vue'
import { ref, watch, computed } from 'vue'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { Spinner } from '@shared-ui/components/ui/spinner/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage
} from '@shared-ui/components/ui/form/index.js'
import ActionBuilder from '@/features/admin/macros/ActionBuilder.vue'
import { useConversationFilters } from '@main/composables/useConversationFilters.js'
import { getTextFromHTML } from '@shared-ui/utils/string'
import { createFormSchema } from './formSchema.js'
import SelectAgentCombobox from '@main/components/combobox/SelectAgentCombobox.vue'
import SelectTeamCombobox from '@main/components/combobox/SelectTeamCombobox.vue'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SelectTag
} from '@shared-ui/components/ui/select/index.js'
import { useI18n } from 'vue-i18n'
import Editor from '@main/components/editor/ConversationEditor.vue'

const { macroActions } = useConversationFilters()
const { t } = useI18n()
const formLoading = ref(false)
const props = defineProps({
  initialValues: {
    type: Object,
    default: () => ({})
  },
  submitForm: {
    type: Function,
    required: true
  },
  submitLabel: {
    type: String,
    default: ''
  },
  isLoading: {
    type: Boolean,
    default: false
  }
})

const submitLabel = computed(() => {
  return (
    props.submitLabel ||
    (props.initialValues.id ? t('globals.messages.save') : t('globals.messages.create'))
  )
})
const form = useForm({
  validationSchema: toTypedSchema(createFormSchema(t)),
  initialValues: {
    visible_when: props.initialValues.visible_when || [
      'replying',
      'starting_conversation',
      'adding_private_note'
    ],
    visibility: props.initialValues.visibility || 'all'
  }
})

const actionConfig = ref({
  actions: macroActions,
  typePlaceholder: t('placeholders.selectAction'),
  valuePlaceholder: t('placeholders.selectValue'),
  addButtonText: t('actions.addAction')
})

const onSubmit = form.handleSubmit(async (values) => {
  // If the text of HTML is empty then set the HTML to empty string
  const textContent = getTextFromHTML(values.message_content)
  if (textContent.length === 0) {
    values.message_content = ''
  }
  props.submitForm(values)
})

watch(
  () => props.initialValues,
  (newValues) => {
    if (Object.keys(newValues).length === 0) return
    form.setValues(newValues, false)
  },
  { immediate: true }
)
</script>
