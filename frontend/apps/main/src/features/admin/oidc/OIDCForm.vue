<template>
  <form @submit="onSubmit" class="space-y-6">
    <FormField name="enabled" v-slot="{ value, handleChange }" v-if="!isNewForm">
      <FormItem>
        <FormControl>
          <div class="flex items-center space-x-2">
            <Checkbox
              :aria-label="$t('globals.terms.enabled')"
              :checked="value"
              @update:checked="handleChange"
            />
            <Label>{{ $t('globals.terms.enabled') }}</Label>
          </div>
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormField name="enabled_for_portal" v-slot="{ value, handleChange }">
      <FormItem>
        <FormControl>
          <div class="flex items-center space-x-2">
            <Checkbox id="enabled-for-portal" :checked="value" @update:checked="handleChange" />
            <Label for="enabled-for-portal">{{ $t('admin.sso.enabledForPortal') }}</Label>
          </div>
        </FormControl>
        <FormMessage />
      </FormItem>
    </FormField>

    <FormGrid>
      <FormField v-slot="{ componentField }" name="provider">
        <FormItem>
          <FormLabel>{{ $t('globals.terms.provider') }}</FormLabel>
          <FormControl>
            <Select v-bind="componentField">
              <SelectTrigger>
                <SelectValue :placeholder="t('placeholders.selectProvider')" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="Google"> Google </SelectItem>
                  <SelectItem value="Microsoft"> Microsoft </SelectItem>
                  <SelectItem value="Custom"> Custom </SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ componentField }" name="name">
        <FormItem>
          <FormLabel>{{ $t('globals.terms.name') }}</FormLabel>
          <FormControl>
            <Input type="text" placeholder="Google" v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>
    </FormGrid>
    <FormGrid>
      <FormField v-slot="{ componentField }" name="provider_url">
        <FormItem>
          <FormLabel>{{ $t('globals.terms.providerURL') }}</FormLabel>
          <FormControl>
            <Input type="text" placeholder="https://accounts.google.com" v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField
        v-slot="{ componentField }"
        name="logo_url"
        v-if="form.values.provider === 'Custom'"
      >
        <FormItem>
          <FormLabel>{{ $t('globals.terms.logoUrl') }}</FormLabel>
          <FormControl>
            <Input type="text" placeholder="https://example.com/logo.svg" v-bind="componentField" />
          </FormControl>
          <FormDescription>{{ $t('admin.sso.logoURLDescription') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>
    </FormGrid>
    <FormGrid>
      <FormField v-slot="{ componentField }" name="client_id">
        <FormItem>
          <FormLabel>{{ $t('globals.terms.clientID') }}</FormLabel>
          <FormControl>
            <Input type="text" placeholder="" v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ componentField }" name="client_secret">
        <FormItem>
          <FormLabel>{{ $t('globals.terms.clientSecret') }}</FormLabel>
          <FormControl>
            <Input type="password" placeholder="" v-bind="componentField" />
          </FormControl>
          <FormMessage />
        </FormItem>
      </FormField>

      <FormField v-slot="{ componentField }" name="redirect_uri" v-if="!isNewForm">
        <FormItem class="col-start-1">
          <FormLabel>{{ $t('globals.terms.callbackURL') }}</FormLabel>
          <FormControl>
            <CopyInput v-bind="componentField" class="font-mono text-xs" />
          </FormControl>
          <FormDescription>{{ $t('admin.sso.setThisUrlForCallback') }}</FormDescription>
          <FormMessage />
        </FormItem>
      </FormField>
    </FormGrid>

    <FormField name="verify_email" v-slot="{ value, handleChange, meta }">
      <FormItem>
        <div class="flex items-center space-x-2">
          <FormControl>
            <Checkbox
              type="button"
              :checked="value"
              @update:checked="(checked) => handleChange(checked, meta.validated)"
            />
          </FormControl>
          <FormLabel>{{ $t('globals.messages.requireVerifiedEmail') }}</FormLabel>
        </div>
        <FormDescription>{{ $t('admin.sso.verifyEmailDescription') }}</FormDescription>
        <FormMessage />
      </FormItem>
    </FormField>

    <Button type="submit" :isLoading="isLoading"> {{ submitLabel }} </Button>
  </form>
</template>

<script setup>
import FormGrid from '@shared-ui/components/FormGrid.vue'
import { watch, computed } from 'vue'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { createFormSchema } from './formSchema.js'
import { Checkbox } from '@shared-ui/components/ui/checkbox/index.js'
import { Label } from '@shared-ui/components/ui/label/index.js'
import { useI18n } from 'vue-i18n'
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
import CopyInput from '@/components/CopyInput.vue'
import { Input } from '@shared-ui/components/ui/input/index.js'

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
    default: () => ''
  },
  isNewForm: {
    type: Boolean
  },
  isLoading: {
    type: Boolean,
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

const form = useForm({
  validationSchema: toTypedSchema(createFormSchema(t))
})

const onSubmit = form.handleSubmit((values) => {
  props.submitForm(values)
})

watch(
  () => props.initialValues,
  (newValues) => {
    form.setValues(
      {
        ...newValues,
        logo_url: newValues?.provider !== 'Custom' ? '' : newValues.logo_url,
        verify_email: newValues?.verify_email ?? true
      },
      false
    )
  },
  { deep: true, immediate: true }
)

// Clear logo_url when switching to Custom if current value is a built-in logo.
watch(
  () => form.values.provider,
  () => {
    if (form.values.provider === 'Custom' && form.values.logo_url?.startsWith('/images/')) {
      form.setFieldValue('logo_url', '', false)
    }
  }
)
</script>
