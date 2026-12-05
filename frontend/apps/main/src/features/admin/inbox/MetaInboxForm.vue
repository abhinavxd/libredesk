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
      <h3 class="ui-heading">{{ $t('admin.inbox.meta.page') }}</h3>
      <p v-if="connectedAs" class="ui-description">
        {{ $t('admin.inbox.meta.connected', { name: connectedAs }) }}
      </p>
      <div class="max-w-xl">
        <FormField v-slot="{ componentField }" name="config.page_id">
          <FormItem>
            <FormLabel>{{ $t('admin.inbox.meta.pageID') }}</FormLabel>
            <FormControl>
              <Input type="text" placeholder="123456789012345" v-bind="componentField" />
            </FormControl>
            <FormDescription>
              {{
                channel === 'instagram'
                  ? $t('admin.inbox.meta.instagramPageID.description')
                  : $t('admin.inbox.meta.pageID.description')
              }}
            </FormDescription>
            <FormMessage />
          </FormItem>
        </FormField>
      </div>
      <div class="max-w-xl">
        <FormField v-slot="{ componentField }" name="config.access_token">
          <FormItem>
            <FormLabel>{{ $t('admin.inbox.meta.accessToken') }}</FormLabel>
            <FormControl>
              <Input type="password" autocomplete="off" placeholder="EAA..." v-bind="componentField" />
            </FormControl>
            <FormDescription>{{ $t('admin.inbox.meta.accessToken.description') }}</FormDescription>
            <FormMessage />
          </FormItem>
        </FormField>
      </div>
      <div class="max-w-xl">
        <FormField v-slot="{ componentField }" name="config.app_secret">
          <FormItem>
            <FormLabel>{{ $t('admin.inbox.meta.appSecret') }}</FormLabel>
            <FormControl>
              <Input type="password" autocomplete="off" v-bind="componentField" />
            </FormControl>
            <FormDescription>{{ $t('admin.inbox.meta.appSecret.description') }}</FormDescription>
            <FormMessage />
          </FormItem>
        </FormField>
      </div>
      <FormField v-slot="{ componentField, handleChange }" name="config.human_agent_tag">
        <FormItem>
          <SwitchField
            :title="$t('admin.inbox.meta.humanAgent')"
            :description="$t('admin.inbox.meta.humanAgent.description')"
            :checked="componentField.modelValue"
            @update:checked="handleChange"
          />
        </FormItem>
      </FormField>
    </div>

    <div class="box p-4 space-y-4">
      <h3 class="ui-heading">{{ $t('admin.inbox.meta.webhook') }}</h3>
      <p v-if="!verifyToken" class="ui-description">{{ $t('admin.inbox.meta.afterCreate') }}</p>
      <template v-else>
        <p class="ui-description flex items-start gap-1.5">
          <Lightbulb class="size-4 mt-0.5 shrink-0" />
          <span>{{ $t('admin.inbox.meta.webhook.description') }}</span>
        </p>
        <div class="max-w-xl space-y-2">
          <Label>{{ $t('globals.terms.callbackURL') }}</Label>
          <div class="flex items-center gap-2">
            <Input :model-value="webhookURL" readonly class="font-mono text-xs" />
            <CopyButton :text="webhookURL" />
          </div>
        </div>
        <div class="max-w-xl space-y-2">
          <Label>{{ $t('admin.inbox.meta.verifyToken') }}</Label>
          <div class="flex items-center gap-2">
            <Input :model-value="verifyToken" readonly class="font-mono text-xs" />
            <CopyButton :text="verifyToken" />
          </div>
        </div>
      </template>
    </div>

    <Button type="submit" :is-loading="isLoading" :disabled="isLoading">
      {{ submitLabel }}
    </Button>
  </form>
</template>

<script setup>
import { watch, computed } from 'vue'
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
import { Lightbulb } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  channel: { type: String, required: true },
  initialValues: { type: Object, default: () => ({}) },
  submitForm: { type: Function, required: true },
  submitLabel: { type: String, default: '' },
  isNewForm: { type: Boolean, default: false },
  isLoading: { type: Boolean, default: false }
})

const { t } = useI18n()

const webhookURL = computed(() => props.initialValues?.webhook_url || '')
const verifyToken = computed(() => props.initialValues?.config?.verify_token || '')
const connectedAs = computed(() => {
  const cfg = props.initialValues?.config || {}
  if (props.channel === 'instagram' && cfg.instagram_username) return '@' + cfg.instagram_username
  return cfg.page_name || ''
})

const submitLabel = computed(
  () =>
    props.submitLabel ||
    (props.isNewForm ? t('globals.messages.create') : t('globals.messages.save'))
)

const required = t('globals.messages.required')
const schema = z.object({
  name: z.string().min(1, required),
  enabled: z.boolean().optional(),
  prompt_tags_on_reply: z.boolean().optional(),
  reopen_window_hours: z.coerce.number().int().min(0).optional(),
  config: z.object({
    page_id: z.string().trim().regex(/^\d+$/, t('validation.invalidValue')),
    access_token: z.string().trim().min(1, required),
    app_secret: z.string().trim().min(1, required),
    human_agent_tag: z.boolean().optional()
  })
})

const form = useForm({
  validationSchema: toTypedSchema(schema),
  initialValues: {
    name: '',
    enabled: true,
    prompt_tags_on_reply: false,
    reopen_window_hours: 48,
    config: { page_id: '', access_token: '', app_secret: '', human_agent_tag: false }
  }
})

const onSubmit = form.handleSubmit(async (values) => {
  await props.submitForm(values)
})

watch(
  () => props.initialValues,
  (newValues) => {
    if (Object.keys(newValues).length === 0) return
    form.setValues(
      {
        ...newValues,
        reopen_window_hours: newValues.reopen_window_hours ?? 0,
        config: {
          page_id: newValues.config?.page_id || '',
          access_token: newValues.config?.access_token || '',
          app_secret: newValues.config?.app_secret || '',
          human_agent_tag: !!newValues.config?.human_agent_tag
        }
      },
      false
    )
  },
  { deep: true, immediate: true }
)
</script>
