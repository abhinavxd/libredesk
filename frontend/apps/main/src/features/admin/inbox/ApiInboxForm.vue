<template>
  <form @submit="onSubmit" class="space-y-6 w-full">
    <FormField v-slot="{ componentField }" name="name">
      <FormItem>
        <FormLabel>{{ $t('globals.terms.name') }}</FormLabel>
        <FormControl>
          <Input type="text" placeholder="" v-bind="componentField" />
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField, handleChange }" name="enabled">
      <FormItem>
        <SwitchField
          :title="$t('globals.terms.enabled')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField, handleChange }" name="prompt_tags_on_reply">
      <FormItem>
        <SwitchField
          :title="$t('admin.inbox.promptTagsOnReply')"
          :description="$t('admin.inbox.promptTagsOnReply.description')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <div class="max-w-xl">
      <FormField v-slot="{ componentField }" name="reopen_window_hours">
        <FormItem>
          <FormLabel>{{ $t('admin.inbox.whatsapp.reopenWindow') }}</FormLabel>
          <FormControl>
            <Input type="number" min="0" placeholder="48" v-bind="componentField" />
          </FormControl>
          <FormDescription>
            {{ $t('admin.inbox.whatsapp.reopenWindow.description') }}
          </FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>
    </div>

    <div class="box p-4 space-y-4">
      <h3 class="ui-heading">{{ $t('admin.inbox.api.outgoing') }}</h3>
      <div class="max-w-xl">
        <FormField v-slot="{ componentField }" name="config.webhook_url">
          <FormItem>
            <FormLabel>{{ $t('admin.inbox.api.webhookURL') }}</FormLabel>
            <FormControl>
              <Input type="url" placeholder="https://" v-bind="componentField" />
            </FormControl>
            <FormDescription>{{ $t('admin.inbox.api.webhookURL.description') }}</FormDescription>
            <FormMessage />
          </FormItem>
        </FormField>
      </div>
      <div v-if="credentials.webhook_secret" class="max-w-xl space-y-2">
        <Label>{{ $t('admin.inbox.api.webhookSecret') }}</Label>
        <div class="flex items-center gap-2">
          <Input :model-value="credentials.webhook_secret" readonly class="font-mono text-xs" />
          <CopyButton :text="credentials.webhook_secret" />
        </div>
        <p class="ui-description">{{ $t('admin.inbox.api.webhookSecret.description') }}</p>
      </div>
    </div>

    <div class="box p-4 space-y-4">
      <h3 class="ui-heading">{{ $t('admin.inbox.api.incoming') }}</h3>
      <p v-if="!credentials.inbound_token" class="ui-description">
        {{ $t('admin.inbox.api.afterCreate') }}
      </p>
      <template v-else>
        <div class="max-w-xl space-y-2">
          <Label>{{ $t('admin.inbox.api.inboundURL') }}</Label>
          <div class="flex items-center gap-2">
            <Input :model-value="credentials.inbound_url" readonly class="font-mono text-xs" />
            <CopyButton :text="credentials.inbound_url" />
          </div>
        </div>
        <div class="max-w-xl space-y-2">
          <Label>{{ $t('admin.inbox.api.inboundToken') }}</Label>
          <div class="flex items-center gap-2">
            <Input :model-value="credentials.inbound_token" readonly class="font-mono text-xs" />
            <CopyButton :text="credentials.inbound_token" />
          </div>
          <p class="ui-description">{{ $t('admin.inbox.api.inboundToken.description') }}</p>
        </div>
        <pre class="text-xs bg-muted rounded-md p-3 overflow-x-auto">{{ example }}</pre>
      </template>
    </div>

    <Button type="submit" :is-loading="isLoading" :disabled="isLoading">
      {{ submitLabel }}
    </Button>
  </form>
</template>

<script setup>
import { watch, computed, ref } from 'vue'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@shared-ui/lib/zodSchema'
import * as z from 'zod'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  FormDescription
} from '@shared-ui/components/ui/form/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import { Label } from '@shared-ui/components/ui/label'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Button } from '@shared-ui/components/ui/button/index.js'
import CopyButton from '@/components/button/CopyButton.vue'
import { useI18n } from 'vue-i18n'
import api from '@/api'

const props = defineProps({
  initialValues: { type: Object, default: () => ({}) },
  submitForm: { type: Function, required: true },
  submitLabel: { type: String, default: '' },
  isNewForm: { type: Boolean, default: false },
  isLoading: { type: Boolean, default: false }
})

const { t } = useI18n()
const credentials = ref({})

const submitLabel = computed(
  () =>
    props.submitLabel ||
    (props.isNewForm ? t('globals.messages.create') : t('globals.messages.save'))
)

const example = computed(
  () =>
    `curl -X POST ${credentials.value.inbound_url} \\\n` +
    `  -H "Authorization: Bearer ${credentials.value.inbound_token}" \\\n` +
    `  -H "Content-Type: application/json" \\\n` +
    `  -d '{"contact": {"identifier": "customer-42", "first_name": "Ana", "email": "ana@example.com"},` +
    ` "message_id": "msg-1001", "content": "Hello!"}'`
)

const schema = z.object({
  name: z.string().min(1, t('globals.messages.required')),
  enabled: z.boolean().optional(),
  prompt_tags_on_reply: z.boolean().optional(),
  reopen_window_hours: z.coerce.number().int().min(0).optional(),
  config: z.object({
    webhook_url: z
      .string()
      .trim()
      .refine((v) => v === '' || /^https?:\/\/[^/\s]+/i.test(v), t('validation.invalidUrl'))
  })
})

const form = useForm({
  validationSchema: toTypedSchema(schema),
  initialValues: {
    name: '',
    enabled: true,
    prompt_tags_on_reply: false,
    reopen_window_hours: 0,
    config: { webhook_url: '' }
  }
})

const onSubmit = form.handleSubmit(async (values) => {
  await props.submitForm(values)
})

watch(
  () => props.initialValues,
  async (newValues) => {
    if (Object.keys(newValues).length === 0) return
    form.setValues(
      {
        ...newValues,
        reopen_window_hours: newValues.reopen_window_hours ?? 0,
        config: { webhook_url: newValues.config?.webhook_url || '' }
      },
      false
    )
    if (newValues.id) {
      const resp = await api.getAPIInboxCredentials(newValues.id)
      credentials.value = resp.data.data
    }
  },
  { deep: true, immediate: true }
)
</script>
