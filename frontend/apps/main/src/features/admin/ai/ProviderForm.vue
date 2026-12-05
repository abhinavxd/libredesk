<template>
  <Card>
    <CardHeader>
      <CardTitle>{{ title }}</CardTitle>
      <CardDescription>{{ description }}</CardDescription>
    </CardHeader>
    <CardContent>
      <form @submit="onSubmit" novalidate class="provider-form space-y-6 w-full">
        <div class="space-y-2">
          <p class="text-sm font-medium leading-none">{{ t('admin.ai.preset') }}</p>
          <Select v-model="selectedPreset" @update:modelValue="applyPreset">
            <SelectTrigger>
              <SelectValue :placeholder="t('globals.terms.custom')" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="p in presets" :key="p.value" :value="p.value">
                {{ p.label }}
              </SelectItem>
            </SelectContent>
          </Select>
          <p class="ui-description">{{ t('admin.ai.presetHint') }}</p>
          <p v-if="isDeepSeek" class="ui-description">{{ t('admin.ai.deepseekHint') }}</p>
        </div>

        <FormGrid class="provider-grid"
          ><FormField v-slot="{ componentField }" name="model">
            <FormItem>
              <FormLabel>{{ t('globals.terms.model') }}</FormLabel>
              <FormControl>
                <Input
                  type="text"
                  :placeholder="showEmbeddingFields ? 'text-embedding-3-small' : 'gpt-5.4-mini'"
                  v-bind="componentField"
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField v-slot="{ componentField }" name="base_url">
            <FormItem>
              <FormLabel>{{ t('admin.ai.baseUrl') }}</FormLabel>
              <FormControl>
                <Input
                  type="text"
                  placeholder="https://api.openai.com/v1"
                  v-bind="componentField"
                />
              </FormControl>
              <FormDescription>{{ t('admin.ai.baseUrlHint') }}</FormDescription>
              <FormMessage />
            </FormItem> </FormField
        ></FormGrid>
        <FormGrid class="provider-grid">
          <FormField v-slot="{ componentField }" name="api_key">
            <FormItem>
              <FormLabel>{{ t('globals.terms.apiKey') }}</FormLabel>
              <FormControl>
                <Input
                  type="password"
                  autocomplete="new-password"
                  :placeholder="hasApiKey ? t('admin.ai.apiKeyPlaceholder') : ''"
                  v-bind="componentField"
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField
            v-if="showCompletionFields"
            v-slot="{ componentField }"
            name="reasoning_effort"
          >
            <FormItem>
              <FormLabel>{{ t('admin.ai.reasoningEffort') }}</FormLabel>
              <FormControl>
                <Input type="text" placeholder="none" v-bind="componentField" />
              </FormControl>
              <FormDescription>{{ t('admin.ai.reasoningEffortHint') }}</FormDescription>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField v-if="showEmbeddingFields" v-slot="{ componentField }" name="dimensions">
            <FormItem>
              <FormLabel>{{ t('admin.ai.dimensions') }}</FormLabel>
              <FormControl>
                <Input type="number" min="1" step="1" placeholder="1536" v-bind="componentField" />
              </FormControl>
              <FormDescription>{{ t('admin.ai.dimensionsHint') }}</FormDescription>
              <FormMessage />
            </FormItem>
          </FormField>
        </FormGrid>
        <template v-if="showCompletionFields"
          ><FormGrid class="provider-grid"
            ><FormField v-slot="{ componentField }" name="temperature">
              <FormItem>
                <FormLabel>{{ t('admin.ai.temperature') }}</FormLabel>
                <FormControl>
                  <Input type="number" step="0.1" min="0" max="2" v-bind="componentField" />
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
            <FormField v-slot="{ componentField }" name="max_tokens">
              <FormItem>
                <FormLabel>{{ t('admin.ai.maxTokens') }}</FormLabel>
                <FormControl>
                  <Input type="number" min="1" step="1" v-bind="componentField" />
                </FormControl>
                <FormMessage />
              </FormItem>
            </FormField>
          </FormGrid>
          <FormField v-slot="{ componentField }" name="instructions">
            <FormItem class="col-span-full">
              <FormLabel>{{ t('admin.ai.instructions') }}</FormLabel>
              <FormControl>
                <Textarea rows="4" v-bind="componentField" />
              </FormControl>
              <FormDescription>{{ t('admin.ai.instructionsHint') }}</FormDescription>
              <FormMessage />
            </FormItem>
          </FormField>
          <FormField v-slot="{ componentField, handleChange }" name="vision">
            <FormItem class="col-span-full">
              <SwitchField
                :title="t('admin.ai.vision')"
                :description="t('admin.ai.visionHint')"
                :checked="componentField.modelValue"
                @update:checked="handleChange"
              />
            </FormItem> </FormField
        ></template>

        <div class="flex gap-2">
          <Button type="submit" :isLoading="formLoading">{{ t('globals.messages.save') }}</Button>
          <Button type="button" variant="secondary" :isLoading="testLoading" @click="onTest">
            {{ t('admin.ai.testConnection') }}
          </Button>
        </div>
      </form>
    </CardContent>
  </Card>
</template>

<script setup>
import FormGrid from '@shared-ui/components/FormGrid.vue'
import { ref, computed, onMounted } from 'vue'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import * as z from 'zod'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import { Textarea } from '@shared-ui/components/ui/textarea/index.js'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select/index.js'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle
} from '@shared-ui/components/ui/card/index.js'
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

const props = defineProps({
  type: { type: String, required: true },
  title: { type: String, default: '' },
  description: { type: String, default: '' },
  showCompletionFields: { type: Boolean, default: false },
  showEmbeddingFields: { type: Boolean, default: false }
})

const { t } = useI18n()
const emitter = useEmitter()
const formLoading = ref(false)
const testLoading = ref(false)
const hasApiKey = ref(false)
const selectedPreset = ref('')
// The provider is "deepseek" only for the DeepSeek preset; everything else is OpenAI-compatible.
const provider = ref('openai')
const isDeepSeek = computed(() => provider.value === 'deepseek')

// Sensible starting values shown when a provider has none saved yet.
// Temperature stays blank: some models reject non-default values, so the provider default is the safe start.
const fieldDefaults = {
  temperature: '',
  maxTokens: props.showCompletionFields ? '1024' : '',
  dimensions: props.showEmbeddingFields ? '1536' : ''
}

// OpenAI-compatible provider presets: pre-fill base URL + model (+ dims for embedding).
const completionPresets = [
  {
    value: 'openai',
    label: 'OpenAI',
    base_url: 'https://api.openai.com/v1',
    model: 'gpt-5.4-mini'
  },
  {
    value: 'anthropic',
    label: 'Anthropic (Claude)',
    base_url: 'https://api.anthropic.com/v1',
    model: 'claude-sonnet-4-6'
  },
  {
    value: 'deepseek',
    label: 'DeepSeek',
    provider: 'deepseek',
    base_url: 'https://api.deepseek.com',
    model: 'deepseek-flash',
    // deepseek-flash reads images; "none" answers without the slower thinking mode.
    vision: true,
    reasoning_effort: 'none'
  },
  {
    value: 'openrouter',
    label: 'OpenRouter',
    base_url: 'https://openrouter.ai/api/v1',
    model: 'openai/gpt-5.4-mini'
  },
  {
    value: 'groq',
    label: 'Groq',
    base_url: 'https://api.groq.com/openai/v1',
    model: 'openai/gpt-oss-120b'
  },
  {
    value: 'together',
    label: 'Together AI',
    base_url: 'https://api.together.ai/v1',
    model: 'meta-llama/Llama-3.3-70B-Instruct-Turbo'
  },
  {
    value: 'ollama',
    label: 'Ollama (local)',
    base_url: 'http://localhost:11434/v1',
    model: 'llama3.1'
  }
]
const embeddingPresets = [
  {
    value: 'openai-small',
    label: 'OpenAI text-embedding-3-small',
    base_url: 'https://api.openai.com/v1',
    model: 'text-embedding-3-small',
    dimensions: '1536'
  },
  {
    value: 'openai-large',
    label: 'OpenAI text-embedding-3-large',
    base_url: 'https://api.openai.com/v1',
    model: 'text-embedding-3-large',
    dimensions: '3072'
  },
  {
    value: 'ollama',
    label: 'Ollama (local)',
    base_url: 'http://localhost:11434/v1',
    model: 'nomic-embed-text',
    dimensions: '768'
  }
]

const presets = computed(() => (props.showEmbeddingFields ? embeddingPresets : completionPresets))

const applyPreset = (value) => {
  const preset = presets.value.find((p) => p.value === value)
  if (!preset) return
  provider.value = preset.provider || 'openai'
  if (preset.vision != null) form.setFieldValue('vision', preset.vision)
  if (preset.reasoning_effort != null) form.setFieldValue('reasoning_effort', preset.reasoning_effort)
  form.setFieldValue('base_url', preset.base_url)
  form.setFieldValue('model', preset.model)
  if (props.showEmbeddingFields && preset.dimensions != null) {
    form.setFieldValue('dimensions', preset.dimensions)
  }
}

// Numeric fields stay string-or-number (what the input emits); blank = not set.
const numberField = () => z.union([z.string(), z.number()]).optional()
const isBlank = (v) => v === '' || v == null
const inRange = (v, min, max) => {
  const n = Number(v)
  return !Number.isNaN(n) && n >= min && n <= max
}
const isPositiveInt = (v) => {
  const n = Number(v)
  return Number.isInteger(n) && n >= 1
}

const form = useForm({
  validationSchema: toTypedSchema(
    z.object({
      model: z.string({ required_error: t('globals.messages.required') }).min(1, {
        message: t('globals.messages.required')
      }),
      base_url: z.string().optional(),
      api_key: z.string().optional(),
      instructions: z.string().optional(),
      reasoning_effort: z.string().optional(),
      temperature: numberField().refine((v) => isBlank(v) || inRange(v, 0, 2), {
        message: t('admin.ai.temperatureRange')
      }),
      max_tokens: numberField().refine((v) => isBlank(v) || isPositiveInt(v), {
        message: t('admin.ai.positiveNumber')
      }),
      dimensions: numberField().refine((v) => isBlank(v) || isPositiveInt(v), {
        message: t('admin.ai.positiveNumber')
      }),
      vision: z.boolean().optional()
    })
  ),
  initialValues: {
    model: '',
    base_url: '',
    api_key: '',
    instructions: '',
    reasoning_effort: '',
    temperature: fieldDefaults.temperature,
    max_tokens: fieldDefaults.maxTokens,
    dimensions: fieldDefaults.dimensions,
    vision: false
  }
})

onMounted(async () => {
  try {
    const resp = await api.getAIConfig(props.type)
    const data = resp.data.data || {}
    hasApiKey.value = !!data.has_api_key
    provider.value = data.provider === 'deepseek' && props.showCompletionFields ? 'deepseek' : 'openai'
    if (isDeepSeek.value) selectedPreset.value = 'deepseek'
    // Defaults only seed a provider with nothing saved; on a saved one an absent value was cleared on purpose.
    const configured = !!(data.model || data.base_url || data.has_api_key)
    const seed = configured ? { temperature: '', maxTokens: '', dimensions: '' } : fieldDefaults
    // Pass false so loading an unconfigured provider doesn't flash a "Required" error before the admin has typed anything.
    form.setValues(
      {
        model: data.model || '',
        base_url: data.base_url || '',
        api_key: data.api_key || '',
        instructions: data.instructions || '',
        reasoning_effort: data.reasoning_effort || '',
        temperature: data.temperature != null ? String(data.temperature) : seed.temperature,
        max_tokens: data.max_tokens ? String(data.max_tokens) : seed.maxTokens,
        dimensions: data.dimensions ? String(data.dimensions) : seed.dimensions,
        vision: !!data.vision
      },
      false
    )
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  }
})

const buildPayload = (values) => {
  const payload = {
    provider: provider.value,
    model: values.model,
    base_url: values.base_url || ''
  }
  payload.api_key = values.api_key || ''
  if (props.showCompletionFields) {
    payload.instructions = values.instructions || ''
    payload.vision = !!values.vision
    payload.reasoning_effort = (values.reasoning_effort || '').trim()
    if (values.temperature !== '' && values.temperature != null)
      payload.temperature = Number(values.temperature)
    if (values.max_tokens !== '' && values.max_tokens != null)
      payload.max_tokens = Number(values.max_tokens)
  }
  if (props.showEmbeddingFields) {
    if (values.dimensions !== '' && values.dimensions != null)
      payload.dimensions = Number(values.dimensions)
  }
  return payload
}

const onTest = async () => {
  const { valid } = await form.validate()
  if (!valid) return
  try {
    testLoading.value = true
    await api.testAIConfig(props.type, buildPayload(form.values))
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('admin.ai.testSuccess')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    testLoading.value = false
  }
}

const onSubmit = form.handleSubmit(async (values) => {
  try {
    formLoading.value = true
    await api.updateAIConfig(props.type, buildPayload(values))
    hasApiKey.value = !!values.api_key
    form.setFieldValue('api_key', hasApiKey.value ? '•'.repeat(10) : '')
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
</script>

<style scoped>
.provider-form {
  container-type: inline-size;
}

.provider-grid.form-grid {
  grid-template-columns: minmax(0, 1fr);
}

@container (min-width: 32rem) {
  .provider-grid.form-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
