<template>
  <form @submit="onSubmit" novalidate class="space-y-6 w-full">
    <FormField v-slot="{ componentField, handleChange }" name="enabled">
      <FormItem>
        <SwitchField
          :title="t('globals.terms.enabled')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField }" name="name">
      <FormItem>
        <FormLabel>{{ t('globals.terms.name') }}</FormLabel>
        <FormControl>
          <Input type="text" v-bind="componentField" />
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.nameHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField }" name="kind">
      <FormItem>
        <FormLabel>{{ t('admin.ai.assistant.kind') }}</FormLabel>
        <FormControl>
          <Select v-bind="componentField">
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="llm">{{ t('admin.ai.assistant.kindOption.llm') }}</SelectItem>
                <SelectItem value="webhook">
                  {{ t('admin.ai.assistant.kindOption.webhook') }}
                </SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.kindHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <template v-if="isBot">
      <FormField v-slot="{ componentField }" name="webhook_url">
        <FormItem>
          <FormLabel>{{ t('admin.ai.assistant.bot.url') }}</FormLabel>
          <FormControl>
            <Input type="url" placeholder="https://" v-bind="componentField" />
          </FormControl>
          <FormDescription>{{ t('admin.ai.assistant.bot.urlHint') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ componentField }" name="webhook_secret">
        <FormItem>
          <FormLabel>{{ t('admin.ai.assistant.bot.secret') }}</FormLabel>
          <FormControl>
            <Input
              type="text"
              autocomplete="off"
              :placeholder="t('admin.ai.assistant.bot.secretPlaceholder')"
              v-bind="componentField"
            />
          </FormControl>
          <FormDescription>{{ t('admin.ai.assistant.bot.secretHint') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>

      <div v-if="initialValues.bot_token" class="space-y-2">
        <Label for="bot-token">{{ t('admin.ai.assistant.bot.token') }}</Label>
        <div class="flex gap-2">
          <Input id="bot-token" :modelValue="initialValues.bot_token" readonly class="font-mono" />
          <Button type="button" variant="outline" @click="copy(initialValues.bot_token)">
            {{ t('globals.terms.copy') }}
          </Button>
          <Button type="button" variant="outline" :isLoading="formLoading" @click="regenerateToken">
            {{ t('admin.ai.assistant.bot.regenerate') }}
          </Button>
        </div>
        <p class="ui-description">{{ t('admin.ai.assistant.bot.tokenHint') }}</p>
        <pre class="text-xs bg-muted rounded-md p-3 overflow-x-auto">{{ apiExample }}</pre>
      </div>
      <p v-else class="ui-description">{{ t('admin.ai.assistant.bot.tokenAfterCreate') }}</p>
    </template>

    <div class="space-y-2">
      <div class="text-sm font-medium leading-none">{{ t('admin.ai.assistant.avatar') }}</div>
      <AvatarUpload
        :src="avatarPreview"
        :initials="avatarInitials"
        :label="t('globals.messages.upload')"
        @upload="onAvatarUpload"
        @remove="onAvatarRemove"
      />
    </div>

    <FormField v-slot="{ componentField }" name="description">
      <FormItem>
        <FormLabel>{{ t('globals.terms.description') }}</FormLabel>
        <FormControl>
          <Textarea
            rows="3"
            :placeholder="t('admin.ai.assistant.descriptionPlaceholder')"
            v-bind="componentField"
          />
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.descriptionHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField }" name="expectation">
      <FormItem>
        <FormLabel>{{ t('admin.ai.assistant.expectation') }}</FormLabel>
        <FormControl>
          <Textarea
            rows="2"
            :placeholder="t('admin.ai.assistant.expectationPlaceholder')"
            v-bind="componentField"
          />
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.expectationHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormGrid compact>
      <FormField v-if="!isBot" v-slot="{ componentField }" name="tone">
        <FormItem>
          <FormLabel>{{ t('admin.ai.assistant.tone') }}</FormLabel>
          <FormControl>
            <Select v-bind="componentField">
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem v-for="tone in tones" :key="tone" :value="tone">
                    {{ t(`admin.ai.assistant.toneOption.${tone}`) }}
                  </SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-if="!isBot" v-slot="{ componentField }" name="response_length">
        <FormItem>
          <FormLabel>{{ t('admin.ai.assistant.responseLength') }}</FormLabel>
          <FormControl>
            <Select v-bind="componentField">
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem v-for="length in responseLengths" :key="length" :value="length">
                    {{ t(`admin.ai.assistant.responseLengthOption.${length}`) }}
                  </SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ componentField }" name="max_turns">
        <FormItem>
          <FormLabel>{{ t('admin.ai.assistant.maxTurns') }}</FormLabel>
          <FormControl>
            <Input type="number" min="1" max="20" v-bind="componentField" />
          </FormControl>
          <FormDescription>{{ t('admin.ai.assistant.maxTurnsHint') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>
    </FormGrid>

    <FormField v-if="!isBot" v-slot="{ componentField, handleChange }" name="languages">
      <FormItem>
        <FormLabel>{{ t('globals.terms.language', 2) }}</FormLabel>
        <FormControl>
          <TagsInput :modelValue="componentField.modelValue" @update:modelValue="handleChange">
            <TagsInputItem v-for="item in componentField.modelValue" :key="item" :value="item">
              <TagsInputItemText />
              <TagsInputItemDelete />
            </TagsInputItem>
            <TagsInputInput :placeholder="t('admin.ai.assistant.languagesPlaceholder')" />
          </TagsInput>
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.languagesHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField
      v-if="!isBot"
      v-slot="{ componentField, handleChange, meta }"
      name="citations_enabled"
    >
      <FormItem>
        <SwitchField
          :title="t('admin.ai.assistant.includeArticleReferences')"
          :description="t('admin.ai.assistant.includeArticleReferencesHint')"
          :checked="componentField.modelValue"
          @update:checked="(value) => handleChange(value, meta.validated)"
        />
      </FormItem>
    </FormField>

    <FormField v-if="!isBot" v-slot="{ componentField, handleChange }" name="handoff_enabled">
      <FormItem>
        <SwitchField
          :title="t('admin.ai.assistant.offerHandoff')"
          :description="t('admin.ai.assistant.offerHandoffHint')"
          :checked="componentField.modelValue"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <FormField v-slot="{ componentField }" name="fallback_team_id">
      <FormItem>
        <FormLabel>{{ t('admin.ai.assistant.fallbackTeam') }}</FormLabel>
        <FormControl>
          <Select v-bind="componentField">
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="none">{{ t('globals.terms.none') }}</SelectItem>
                <SelectItem v-for="team in teams" :key="team.id" :value="String(team.id)">
                  {{ team.name }}
                </SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.fallbackTeamHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-if="!isBot" v-slot="{ componentField }" name="instructions">
      <FormItem>
        <FormLabel>{{ t('admin.ai.assistant.instructions') }}</FormLabel>
        <FormControl>
          <Textarea
            rows="6"
            :placeholder="t('admin.ai.assistant.instructionsPlaceholder')"
            v-bind="componentField"
          />
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.instructionsHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField v-if="!isBot" v-slot="{ componentField }" name="guardrails">
      <FormItem>
        <FormLabel>{{ t('admin.ai.assistant.guardrails') }}</FormLabel>
        <FormControl>
          <Textarea
            rows="6"
            :placeholder="t('admin.ai.assistant.guardrailsPlaceholder')"
            v-bind="componentField"
          />
        </FormControl>
        <FormDescription>{{ t('admin.ai.assistant.guardrailsHint') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <div v-if="!isBot" class="space-y-2">
      <div class="text-sm font-medium leading-none">{{ t('admin.ai.assistant.tools') }}</div>
      <p class="ui-description">{{ t('admin.ai.assistant.toolsHint') }}</p>
      <div class="space-y-3 mt-3">
        <div v-for="tool in tools" :key="tool.id" class="flex items-center space-x-2">
          <Checkbox
            :id="`tool-${tool.id}`"
            :checked="selectedToolIds.includes(tool.id)"
            @update:checked="(checked) => toggleTool(tool.id, checked)"
          />
          <label :for="`tool-${tool.id}`" class="text-sm font-medium leading-none cursor-pointer">
            {{ tool.display_name }}
          </label>
        </div>
        <p v-if="!tools.length" class="ui-description">
          {{ t('admin.ai.assistant.toolsEmpty') }}
        </p>
      </div>
    </div>

    <div class="flex justify-end mt-10">
      <Button type="submit" :isLoading="formLoading">
        {{ isEditing ? t('globals.messages.save') : t('globals.messages.create') }}
      </Button>
    </div>
  </form>
</template>

<script setup>
import FormGrid from '@shared-ui/components/FormGrid.vue'
import { computed, ref, watch, onMounted } from 'vue'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import * as z from 'zod'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import { Textarea } from '@shared-ui/components/ui/textarea/index.js'
import { Checkbox } from '@shared-ui/components/ui/checkbox/index.js'
import {
  TagsInput,
  TagsInputInput,
  TagsInputItem,
  TagsInputItemDelete,
  TagsInputItemText
} from '@shared-ui/components/ui/tags-input'
import { AvatarUpload } from '@shared-ui/components/ui/avatar'
import { Label } from '@shared-ui/components/ui/label/index.js'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select/index.js'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage
} from '@shared-ui/components/ui/form/index.js'
import { useEmitter } from '@/composables/useEmitter.js'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useI18n } from 'vue-i18n'
import api from '@/api'

const tones = ['friendly', 'professional', 'neutral', 'casual']
const responseLengths = ['concise', 'balanced', 'detailed']

const props = defineProps({
  initialValues: { type: Object, default: () => ({}) },
  isEditing: { type: Boolean, default: false },
  submitForm: { type: Function, required: true }
})

const { t } = useI18n()
const emitter = useEmitter()
const formLoading = ref(false)
const tools = ref([])
const teams = ref([])
const selectedToolIds = ref([])
const avatarFile = ref(null)
const avatarPreview = ref('')
const removeAvatar = ref(false)

const avatarInitials = computed(
  () => (form.values.name || '').trim().charAt(0).toUpperCase() || 'A'
)

const onAvatarUpload = (file) => {
  if (!file) return
  avatarFile.value = file
  avatarPreview.value = URL.createObjectURL(file)
  removeAvatar.value = false
}

const onAvatarRemove = () => {
  avatarFile.value = null
  avatarPreview.value = ''
  removeAvatar.value = true
}

const form = useForm({
  validationSchema: toTypedSchema(
    z
      .object({
        name: z
          .string({ required_error: t('globals.messages.required') })
          .min(1, { message: t('globals.messages.required') }),
        description: z.string().optional(),
        expectation: z.string().optional(),
        tone: z.string().optional(),
        response_length: z.string().optional(),
        max_turns: z.coerce
          .number()
          .int()
          .min(1, { message: t('admin.ai.assistant.maxTurnsHint') })
          .max(20, { message: t('admin.ai.assistant.maxTurnsHint') }),
        fallback_team_id: z.string().optional(),
        handoff_enabled: z.boolean().optional(),
        citations_enabled: z.boolean().optional(),
        languages: z.array(z.string()).optional(),
        instructions: z.string().optional(),
        guardrails: z.string().optional(),
        enabled: z.boolean().optional(),
        kind: z.enum(['llm', 'webhook']),
        webhook_url: z.string().optional(),
        webhook_secret: z.string().max(256).optional()
      })
      .refine((v) => v.kind !== 'webhook' || /^https?:\/\/[^/\s]+/i.test(v.webhook_url || ''), {
        message: t('ai.agent.botInvalidURL'),
        path: ['webhook_url']
      })
  ),
  initialValues: {
    name: '',
    description: '',
    expectation: '',
    tone: 'friendly',
    response_length: 'balanced',
    max_turns: 6,
    fallback_team_id: 'none',
    handoff_enabled: true,
    citations_enabled: true,
    languages: [],
    instructions: '',
    guardrails: '',
    enabled: true,
    kind: 'llm',
    webhook_url: '',
    webhook_secret: ''
  }
})

const isBot = computed(() => form.values.kind === 'webhook')
const regenerate = ref(false)

const apiExample = computed(
  () =>
    `curl -X POST ${window.location.origin}/api/v1/bot/conversations/<conversation_uuid>/actions \\\n` +
    `  -H "Authorization: Bearer ${props.initialValues.bot_token || '<token>'}" \\\n` +
    `  -H "Content-Type: application/json" \\\n` +
    `  -d '{"reply": "Hello!", "action": "handoff", "reason": "Asked for a person"}'`
)

const copy = async (text) => {
  await navigator.clipboard.writeText(text)
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.copied') })
}

const regenerateToken = async () => {
  regenerate.value = true
  try {
    await onSubmit()
  } finally {
    regenerate.value = false
  }
}

const toggleTool = (id, checked) => {
  if (checked) {
    if (!selectedToolIds.value.includes(id)) selectedToolIds.value.push(id)
  } else {
    selectedToolIds.value = selectedToolIds.value.filter((t) => t !== id)
  }
}

watch(
  () => props.initialValues,
  (values) => {
    form.setValues(
      {
        name: values.name || '',
        description: values.description || '',
        expectation: values.expectation || '',
        tone: values.tone || 'friendly',
        response_length: values.response_length || 'balanced',
        max_turns: values.max_turns ?? 6,
        fallback_team_id: values.fallback_team_id ? String(values.fallback_team_id) : 'none',
        handoff_enabled: values.handoff_enabled ?? true,
        citations_enabled: values.citations_enabled ?? !props.isEditing,
        languages: [...(values.languages || [])],
        instructions: values.instructions || '',
        guardrails: values.guardrails || '',
        enabled: values.enabled ?? true,
        kind: values.kind || 'llm',
        webhook_url: values.webhook_url || '',
        webhook_secret: values.webhook_secret || ''
      },
      false
    )
    selectedToolIds.value = [...(values.tool_ids || [])]
    avatarFile.value = null
    avatarPreview.value = values.avatar_url || ''
    removeAvatar.value = false
    form.setErrors({})
  },
  { immediate: true, deep: true }
)

onMounted(async () => {
  try {
    const [toolsResp, teamsResp] = await Promise.all([api.getAITools(), api.getTeamsCompact()])
    tools.value = (toolsResp.data.data || []).filter((tool) => tool.enabled)
    teams.value = teamsResp.data.data || []
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }
})

const onSubmit = form.handleSubmit(async (values) => {
  try {
    formLoading.value = true
    const payload = {
      name: values.name,
      description: values.description || '',
      expectation: values.expectation || '',
      tone: values.tone || 'friendly',
      response_length: values.response_length || 'balanced',
      max_turns: Number(values.max_turns),
      fallback_team_id:
        values.fallback_team_id && values.fallback_team_id !== 'none'
          ? Number(values.fallback_team_id)
          : null,
      handoff_enabled: !!values.handoff_enabled,
      citations_enabled: !!values.citations_enabled,
      languages: values.languages || [],
      instructions: values.instructions || '',
      guardrails: values.guardrails || '',
      enabled: !!values.enabled,
      remove_avatar: removeAvatar.value,
      tool_ids: [...selectedToolIds.value],
      kind: values.kind,
      webhook_url: values.kind === 'webhook' ? values.webhook_url || '' : '',
      webhook_secret: values.kind === 'webhook' ? values.webhook_secret || '' : '',
      regenerate_token: regenerate.value
    }
    const formData = new FormData()
    formData.append('data', JSON.stringify(payload))
    if (avatarFile.value) {
      formData.append('files', avatarFile.value)
    }
    await props.submitForm(formData)
  } finally {
    formLoading.value = false
  }
})
</script>
