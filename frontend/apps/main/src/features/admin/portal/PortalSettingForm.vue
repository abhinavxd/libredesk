<template>
  <form @submit="onSubmit" novalidate class="space-y-6 w-full">
    <div :class="FIELD_GRID_CLASS">
      <FormField v-slot="{ value, handleChange, meta }" name="enabled">
        <FormItem class="md:col-span-2">
          <SwitchField
            :title="t('globals.terms.enabled')"
            :checked="value"
            @update:checked="handleChange($event, meta.validated)"
          />
        </FormItem>
      </FormField>

      <FormField v-slot="{ value, handleChange, meta }" name="tickets_from_article_only">
        <FormItem class="md:col-span-2">
          <SwitchField
            :title="t('admin.portal.articleOnlyTickets')"
            :description="t('admin.portal.articleOnlyTickets.description')"
            :checked="value"
            @update:checked="handleChange($event, meta.validated)"
          />
        </FormItem>
      </FormField>

      <FormField v-slot="{ value, handleChange, meta }" name="inbox_id">
        <FormItem>
          <FormLabel>{{ t('globals.terms.inbox') }}</FormLabel>
          <Select :model-value="value" @update:model-value="handleChange($event, meta.validated)">
            <FormControl>
              <SelectTrigger>
                <SelectValue :placeholder="t('placeholders.selectInbox')" />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="0">{{ t('globals.terms.none') }}</SelectItem>
                <SelectItem v-for="inb in inboxes" :key="inb.id" :value="inb.id.toString()">
                  {{ inb.name }}
                </SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
          <FormDescription>{{ t('admin.portal.inbox.description') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ value, handleChange, meta }" name="help_center_id">
        <FormItem>
          <FormLabel>{{ t('globals.terms.helpCenter') }}</FormLabel>
          <Select :model-value="value" @update:model-value="handleChange($event, meta.validated)">
            <FormControl>
              <SelectTrigger>
                <SelectValue :placeholder="t('globals.messages.selectHelpCenter')" />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="0">{{ t('globals.terms.none') }}</SelectItem>
                <SelectItem v-for="hc in helpCenters" :key="hc.id" :value="hc.id.toString()">
                  {{ hc.name }}
                </SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
          <FormDescription>{{ t('admin.portal.helpCenter.description') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ value, handleChange, meta }" name="form_id">
        <FormItem>
          <FormLabel>{{ t('globals.terms.defaultTicketForm') }}</FormLabel>
          <Select :model-value="value" @update:model-value="handleChange($event, meta.validated)">
            <FormControl>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="0">{{ t('globals.terms.none') }}</SelectItem>
                <SelectItem v-for="f in ticketForms" :key="f.id" :value="f.id.toString()">
                  {{ f.name }}
                </SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
          <FormDescription>{{ t('admin.portalForm.default.description') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ value, handleChange, meta }" name="reply_time_message">
        <FormItem>
          <FormLabel>{{ t('admin.portal.replyTimeMessage') }}</FormLabel>
          <FormControl>
            <Input :model-value="value" @update:model-value="handleChange($event, meta.validated)" />
          </FormControl>
          <FormDescription>{{ t('admin.portal.replyTimeMessage.description') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>
    </div>

    <fieldset class="space-y-4">
      <legend class="ui-heading">{{ t('globals.terms.attachment', 2) }}</legend>
      <p class="ui-description">
        {{ t('admin.portal.attachmentLimits.description', { size: maxUploadSize }) }}
      </p>
      <div :class="FIELD_GRID_CLASS">
        <FormField
          v-for="limit in attachmentLimits"
          :key="limit.name"
          v-slot="{ value, handleChange, meta }"
          :name="limit.name"
        >
          <FormItem>
            <FormLabel>{{ t(limit.label) }}</FormLabel>
            <FormControl>
              <Input
                type="number"
                min="1"
                :max="limit.max"
                step="1"
                :model-value="value"
                @update:model-value="handleChange($event, meta.validated)"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
      </div>
    </fieldset>

    <fieldset class="space-y-4">
      <legend class="ui-heading">{{ t('globals.terms.statusLabel', 2) }}</legend>
      <p class="ui-description">{{ t('admin.portal.statusLabels.description') }}</p>
      <div :class="FIELD_GRID_CLASS">
        <div class="space-y-4">
          <FormField
            v-for="status in statusLabels"
            :key="status.name"
            v-slot="{ value, handleChange, meta }"
            :name="status.name"
          >
            <FormItem>
              <FormLabel>{{ t(status.label) }}</FormLabel>
              <FormControl>
                <Input
                  :model-value="value"
                  :placeholder="t(status.label)"
                  @update:model-value="handleChange($event, meta.validated)"
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
        </div>
      </div>
    </fieldset>

    <Button type="submit" :isLoading="formLoading">{{ t('globals.messages.save') }}</Button>
  </form>
</template>

<script setup>
const FIELD_GRID_CLASS = 'grid gap-6 md:grid-cols-2'

import { computed, watch, ref } from 'vue'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { createFormSchema } from './formSchema.js'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  FormDescription
} from '@shared-ui/components/ui/form/index.js'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select/index.js'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useEmitter } from '@main/composables/useEmitter.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useI18n } from 'vue-i18n'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Input } from '@shared-ui/components/ui/input'
import { useAppSettingsStore } from '@main/stores/appSettings'

const statusLabels = [
  { name: 'status_in_progress', label: 'globals.terms.inProgress' },
  { name: 'status_awaiting_reply', label: 'globals.messages.awaitingYourReply' },
  { name: 'status_resolved', label: 'globals.terms.resolved' }
]

const emitter = useEmitter()
const { t } = useI18n()
const formLoading = ref(false)
const appSettings = useAppSettingsStore()
const maxUploadSize = computed(
  () => Number(appSettings.settings['app.max_file_upload_size']) || 500
)
const attachmentLimits = computed(() => [
  { name: 'max_attachments', label: 'globals.messages.maxAttachmentCount', max: 100 },
  {
    name: 'max_attachment_size_mb',
    label: 'globals.messages.maxAttachmentSize',
    max: maxUploadSize.value
  }
])
const props = defineProps({
  initialValues: {
    type: Object,
    required: false
  },
  inboxes: {
    type: Array,
    default: () => []
  },
  helpCenters: {
    type: Array,
    default: () => []
  },
  ticketForms: {
    type: Array,
    default: () => []
  },
  submitForm: {
    type: Function,
    required: true
  }
})

const form = useForm({
  validationSchema: computed(() =>
    toTypedSchema(createFormSchema(t, props.helpCenters, maxUploadSize.value))
  )
})

const onSubmit = form.handleSubmit(async (values) => {
  try {
    formLoading.value = true
    await props.submitForm(values)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    formLoading.value = false
  }
})

watch(
  () => props.initialValues,
  (newValues) => {
    if (Object.keys(newValues).length === 0) {
      return
    }
    form.setValues(
      {
        enabled: Boolean(newValues.enabled),
        tickets_from_article_only: Boolean(newValues.tickets_from_article_only),
        inbox_id: String(newValues.inbox_id || 0),
        help_center_id: String(newValues.help_center_id || 0),
        form_id: String(newValues.form_id || 0),
        max_attachments: newValues.max_attachments ?? 5,
        max_attachment_size_mb: newValues.max_attachment_size_mb || maxUploadSize.value,
        status_in_progress: newValues.status_in_progress || '',
        status_awaiting_reply: newValues.status_awaiting_reply || '',
        status_resolved: newValues.status_resolved || '',
        reply_time_message: newValues.reply_time_message || ''
      },
      false
    )
  },
  { deep: true, immediate: true }
)
</script>
