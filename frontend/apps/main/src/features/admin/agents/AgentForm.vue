<template>
  <form @submit.prevent="onSubmit" novalidate class="space-y-8">
    <div v-if="!isNewForm" class="flex items-center gap-4">
      <Avatar class="size-14">
        <AvatarImage :src="props.initialValues.avatar_url || ''" :alt="Avatar" />
        <AvatarFallback>
          {{ getInitials(props.initialValues.first_name, props.initialValues.last_name) }}
        </AvatarFallback>
      </Avatar>
      <div class="min-w-0 space-y-1">
        <div class="flex items-center gap-2">
          <h3 class="ui-heading">
            {{ props.initialValues.first_name }} {{ props.initialValues.last_name }}
          </h3>
          <Badge :class="['px-2 rounded-full text-xs font-medium', availabilityStatus.color]">
            {{ availabilityStatus.text }}
          </Badge>
        </div>
        <p class="text-xs text-muted-foreground">
          {{ $t('globals.terms.lastActive') }}
          {{ formatTimestamp(props.initialValues.last_active_at) }} ·
          {{ $t('globals.terms.lastLogin') }}
          {{ formatTimestamp(props.initialValues.last_login_at) }}
        </p>
      </div>
    </div>

    <FormField v-slot="{ value, handleChange }" type="checkbox" name="enabled" v-if="!isNewForm">
      <FormItem>
        <SwitchField
          :title="$t('globals.terms.enabled')"
          :checked="value"
          @update:checked="handleChange"
        />
      </FormItem>
    </FormField>

    <fieldset class="min-w-0">
      <legend :class="SECTION_HEADING_CLASS">{{ $t('globals.terms.profile') }}</legend>
      <FormGrid
        ><FormField v-slot="{ field }" name="first_name">
          <FormItem v-auto-animate>
            <FormLabel>{{ $t('globals.terms.firstName') }}</FormLabel>
            <FormControl>
              <Input type="text" placeholder="" v-bind="field" />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ field }" name="last_name">
          <FormItem>
            <FormLabel>{{ $t('globals.terms.lastName') }}</FormLabel>
            <FormControl>
              <Input type="text" placeholder="" v-bind="field" />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ field }" name="email">
          <FormItem v-auto-animate>
            <FormLabel>{{ $t('globals.terms.email') }}</FormLabel>
            <FormControl>
              <Input type="email" placeholder="" v-bind="field" />
            </FormControl>
            <FormMessage />
          </FormItem> </FormField
      ></FormGrid>
    </fieldset>

    <fieldset class="min-w-0">
      <legend :class="SECTION_HEADING_CLASS">{{ $t('globals.messages.teamsAndRoles') }}</legend>
      <FormGrid
        ><FormField v-slot="{ componentField, handleChange }" name="teams">
          <FormItem v-auto-animate>
            <FormLabel>{{ $t('globals.terms.team', 2) }}</FormLabel>
            <FormControl>
              <SelectTag
                :items="teamOptions"
                :placeholder="t('placeholders.selectTeams')"
                v-model="componentField.modelValue"
                @update:modelValue="handleChange"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ componentField, handleChange }" name="roles">
          <FormItem v-auto-animate>
            <FormLabel>{{ $t('globals.terms.role', 2) }}</FormLabel>
            <FormControl>
              <SelectTag
                :items="roleOptions"
                :placeholder="t('role.select')"
                v-model="componentField.modelValue"
                @update:modelValue="handleChange"
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ componentField }" name="availability_status" v-if="!isNewForm">
          <FormItem>
            <FormLabel>{{ t('globals.terms.availabilityStatus') }}</FormLabel>
            <FormControl>
              <Select v-bind="componentField" v-model="componentField.modelValue">
                <SelectTrigger>
                  <SelectValue :placeholder="t('agent.selectAvailabilityStatus')" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="active_group">{{ t('globals.terms.active') }}</SelectItem>
                    <SelectItem value="away_manual">{{ t('globals.terms.away') }}</SelectItem>
                    <SelectItem value="away_and_reassigning">
                      {{ t('globals.terms.awayReassigning') }}
                    </SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormControl>
            <FormMessage />
          </FormItem> </FormField
      ></FormGrid>
    </fieldset>

    <fieldset v-if="!isNewForm" class="min-w-0">
      <legend :class="SECTION_HEADING_CLASS">{{ $t('globals.terms.security') }}</legend>
      <FormGrid>
        <FormField v-slot="{ field }" name="new_password">
          <FormItem>
            <FormLabel>{{ t('globals.terms.setPassword') }}</FormLabel>
            <FormControl>
              <Input type="password" placeholder="" v-bind="field" />
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <AgentTwoFactor v-if="props.initialValues.id" :agentId="props.initialValues.id" />

        <div class="col-start-1 space-y-2">
          <Label class="text-muted-foreground">{{ $t('globals.terms.apiKey') }}</Label>
          <div class="flex h-9 items-center gap-3 rounded-md border border-input px-3">
            <span
              v-if="apiKeyData.api_key"
              class="truncate font-mono text-sm"
              :title="apiKeyData.api_key"
            >
              {{ apiKeyData.api_key }}
            </span>
            <span v-else class="truncate text-sm text-muted-foreground">
              {{ $t('admin.agent.apiKey.noKey') }}
            </span>
            <div class="ml-auto flex shrink-0 -mr-2">
              <Button
                v-if="!apiKeyData.api_key"
                type="button"
                variant="ghost"
                size="xs"
                :disabled="isAPIKeyLoading"
                @click="generateAPIKey"
              >
                {{ $t('agent.generateApiKey') }}
              </Button>
              <template v-else>
                <CopyButton :text="apiKeyData.api_key" :aria-label="$t('globals.terms.copy')" />
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  :disabled="isAPIKeyLoading"
                  @click="regenerateAPIKey"
                >
                  {{ $t('globals.messages.regenerate') }}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  class="text-destructive hover:text-destructive"
                  :disabled="isAPIKeyLoading"
                  @click="revokeAPIKey"
                >
                  {{ $t('globals.messages.revoke') }}
                </Button>
              </template>
            </div>
          </div>
          <p class="ui-description">
            <template v-if="apiKeyLastUsedAt">
              {{ $t('globals.messages.lastUsed') }}:
              {{ format(new Date(apiKeyLastUsedAt), 'PPpp') }}.
            </template>
            {{ $t('admin.agent.apiKey.description') }}
          </p>
        </div>
      </FormGrid>
    </fieldset>

    <!-- API Key Display Dialog -->
    <Dialog v-model:open="showAPIKeyDialog">
      <DialogContent class="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {{ $t('toast.apiKeyGenerated') }}
          </DialogTitle>
          <DialogDescription> </DialogDescription>
        </DialogHeader>
        <div class="space-y-4">
          <div>
            <Label class="text-sm font-medium">{{ $t('globals.terms.apiKey') }}</Label>
            <div class="flex items-center gap-2 mt-1">
              <Input v-model="newAPIKeyData.api_key" readonly class="font-mono text-sm" />
              <CopyButton
                :text="newAPIKeyData.api_key"
                variant="outline"
                size="sm"
                :show-text="false"
              />
            </div>
          </div>
          <div>
            <Label class="text-sm font-medium">{{ $t('globals.terms.secret') }}</Label>
            <div class="flex items-center gap-2 mt-1">
              <Input v-model="newAPIKeyData.api_secret" readonly class="font-mono text-sm" />
              <CopyButton
                :text="newAPIKeyData.api_secret"
                variant="outline"
                size="sm"
                :show-text="false"
              />
            </div>
          </div>
          <Alert>
            <AlertTriangle class="h-4 w-4" />
            <AlertTitle>{{ $t('globals.terms.warning') }}</AlertTitle>
            <AlertDescription>
              {{ $t('admin.agent.apiKey.warningMessage') }}
            </AlertDescription>
          </Alert>
        </div>
        <DialogFooter>
          <Button type="button" @click="closeAPIKeyModal">{{
            $t('globals.messages.close')
          }}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <FormField name="send_welcome_email" v-slot="{ value, handleChange }" v-if="isNewForm">
      <FormItem>
        <FormControl>
          <div class="flex items-center space-x-2">
            <Checkbox :checked="value" @update:checked="handleChange" />
            <Label>{{ $t('globals.terms.sendWelcomeEmail') }}</Label>
          </div>
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <Button type="submit" :isLoading="isLoading"> {{ submitLabel }} </Button>
  </form>
</template>

<script setup>
import FormGrid from '@shared-ui/components/FormGrid.vue'
import { watch, onMounted, ref, computed } from 'vue'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { createFormSchema } from './formSchema.js'
import { Checkbox } from '@shared-ui/components/ui/checkbox/index.js'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Label } from '@shared-ui/components/ui/label/index.js'
import { vAutoAnimate } from '@formkit/auto-animate/vue'
import { Badge } from '@shared-ui/components/ui/badge/index.js'
import { AlertTriangle } from 'lucide-vue-next'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage
} from '@shared-ui/components/ui/form/index.js'
import CopyButton from '@/components/button/CopyButton.vue'
import AgentTwoFactor from './AgentTwoFactor.vue'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar/index.js'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select/index.js'
import { SelectTag } from '@shared-ui/components/ui/select/index.js'
import { Input } from '@shared-ui/components/ui/input/index.js'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@shared-ui/components/ui/dialog/index.js'
import { Alert, AlertDescription, AlertTitle } from '@shared-ui/components/ui/alert/index.js'
import { useI18n } from 'vue-i18n'
import { useEmitter } from '@main/composables/useEmitter.js'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { format } from 'date-fns'
import api from '@main/api/index.js'

const SECTION_HEADING_CLASS = 'mb-4 ui-heading'

const props = defineProps({
  initialValues: {
    type: Object,
    required: false
  },
  submitForm: {
    type: Function,
    required: true
  },
  submitLabel: {
    type: String,
    required: false,
    default: ''
  },
  isNewForm: {
    type: Boolean,
    required: false,
    default: false
  },
  isLoading: {
    Type: Boolean,
    required: false
  }
})
const { t } = useI18n()
const submitLabel = computed(() => {
  return (
    props.submitLabel ||
    (props.isNewForm ? t('globals.messages.create') : t('globals.messages.save'))
  )
})
const teams = ref([])
const roles = ref([])
const emitter = useEmitter()

const apiKeyData = ref({
  api_key: props.initialValues?.api_key || '',
  api_secret: ''
})
const apiKeyLastUsedAt = ref(props.initialValues?.api_key_last_used_at || null)
const newAPIKeyData = ref({
  api_key: '',
  api_secret: ''
})
const showAPIKeyDialog = ref(false)
const isAPIKeyLoading = ref(false)

onMounted(async () => {
  try {
    const [teamsResp, rolesResp] = await Promise.allSettled([api.getTeamsCompact(), api.getRoles()])
    if (teamsResp.status === 'fulfilled') teams.value = teamsResp.value.data.data
    if (rolesResp.status === 'fulfilled') roles.value = rolesResp.value.data.data
  } catch (err) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: t('globals.messages.somethingWentWrong')
    })
  }
})

const availabilityStatus = computed(() => {
  const status = form.values.availability_status
  if (status === 'active_group')
    return { text: t('globals.terms.active'), color: 'bg-success text-success-foreground' }
  if (status === 'away_manual')
    return { text: t('globals.terms.away'), color: 'bg-warning text-warning-foreground' }
  if (status === 'away_and_reassigning')
    return { text: t('globals.terms.awayReassigning'), color: 'bg-warning text-warning-foreground' }
  return { text: t('globals.terms.offline'), color: 'bg-muted text-muted-foreground' }
})

const teamOptions = computed(() =>
  teams.value.map((team) => ({ label: team.name, value: team.name }))
)
const roleOptions = computed(() =>
  roles.value.map((role) => ({ label: role.name, value: role.name }))
)

const form = useForm({
  validationSchema: toTypedSchema(createFormSchema(t))
})

const onSubmit = form.handleSubmit((values) => {
  if (values.availability_status === 'active_group') {
    values.availability_status = 'online'
  }
  props.submitForm(values)
})

const formatTimestamp = (value) => (value ? format(new Date(value), 'd MMM yyyy, h:mm a') : 'N/A')

const getInitials = (firstName, lastName) => {
  if (!firstName && !lastName) return ''
  if (!firstName) return lastName.charAt(0).toUpperCase()
  if (!lastName) return firstName.charAt(0).toUpperCase()
  return `${firstName.charAt(0).toUpperCase()}${lastName.charAt(0).toUpperCase()}`
}

const generateAPIKey = async () => {
  if (!props.initialValues?.id) return

  try {
    isAPIKeyLoading.value = true
    const response = await api.generateAPIKey(props.initialValues.id)
    if (response.data) {
      const responseData = response.data.data
      newAPIKeyData.value = {
        api_key: responseData.api_key,
        api_secret: responseData.api_secret
      }
      apiKeyData.value.api_key = responseData.api_key

      // Clear the last used timestamp since this is a new API key
      apiKeyLastUsedAt.value = null

      showAPIKeyDialog.value = true
      emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
        description: t('agent.apiKeyGenerated')
      })
    }
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: t('globals.messages.somethingWentWrong')
    })
  } finally {
    isAPIKeyLoading.value = false
  }
}

const regenerateAPIKey = async () => {
  await generateAPIKey()
}

const revokeAPIKey = async () => {
  if (!props.initialValues?.id) return
  try {
    isAPIKeyLoading.value = true
    await api.revokeAPIKey(props.initialValues.id)
    apiKeyData.value.api_key = ''
    apiKeyData.value.api_secret = ''
    apiKeyLastUsedAt.value = null
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('agent.apiKeyRevoked')
    })
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: t('globals.messages.somethingWentWrong')
    })
  } finally {
    isAPIKeyLoading.value = false
  }
}

const closeAPIKeyModal = () => {
  showAPIKeyDialog.value = false
  newAPIKeyData.value = { api_key: '', api_secret: '' }
}

watch(
  () => props.initialValues,
  (newValues) => {
    // Hack.
    if (Object.keys(newValues).length > 0) {
      setTimeout(() => {
        if (
          newValues.availability_status === 'away' ||
          newValues.availability_status === 'offline' ||
          newValues.availability_status === 'online'
        ) {
          newValues.availability_status = 'active_group'
        }
        form.setValues(newValues, false)
        form.setFieldValue(
          'teams',
          newValues.teams.map((team) => team.name)
        )

        // Update API key data
        apiKeyData.value.api_key = newValues.api_key || ''
        apiKeyLastUsedAt.value = newValues.api_key_last_used_at || null
      }, 0)
    }
  },
  { deep: true, immediate: true }
)
</script>
