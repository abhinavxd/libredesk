<template>
  <Dialog v-model:open="open">
    <DialogContent class="sm:max-w-lg">
      <DialogHeader>
        <DialogTitle>{{ $t('report.schedule.title') }}</DialogTitle>
        <DialogDescription>{{ $t('report.schedule.description') }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-5" @submit="onSubmit">
        <p v-if="report.schedule?.last_error" class="rounded-md border border-border p-3 text-sm" role="alert">
          {{ $t('report.schedule.lastError', { error: report.schedule.last_error }) }}
        </p>
        <div class="grid gap-4 sm:grid-cols-3">
          <FormField v-slot="{ componentField }" name="frequency">
            <FormItem>
              <FormLabel>{{ $t('globals.terms.frequency') }}</FormLabel>
              <Select v-bind="componentField">
                <FormControl><SelectTrigger><SelectValue /></SelectTrigger></FormControl>
                <SelectContent>
                  <SelectItem v-for="value in FREQUENCIES" :key="value" :value="value">{{ $t(`globals.terms.${value}`) }}</SelectItem>
                </SelectContent>
              </Select>
            </FormItem>
          </FormField>
          <FormField v-if="form.values.frequency === 'weekly'" v-slot="{ componentField }" name="weekday">
            <FormItem>
              <FormLabel>{{ $t('globals.terms.day') }}</FormLabel>
              <Select v-bind="componentField">
                <FormControl><SelectTrigger><SelectValue /></SelectTrigger></FormControl>
                <SelectContent>
                  <SelectItem v-for="(name, i) in WEEKDAYS" :key="name" :value="String(i + 1)">{{ name }}</SelectItem>
                </SelectContent>
              </Select>
            </FormItem>
          </FormField>
          <FormField v-if="form.values.frequency === 'monthly'" v-slot="{ componentField }" name="month_day">
            <FormItem>
              <FormLabel>{{ $t('report.schedule.monthDay') }}</FormLabel>
              <Select v-bind="componentField">
                <FormControl><SelectTrigger><SelectValue /></SelectTrigger></FormControl>
                <SelectContent>
                  <SelectItem v-for="day in 31" :key="day" :value="String(day)">{{ day }}</SelectItem>
                </SelectContent>
              </Select>
            </FormItem>
          </FormField>
          <FormField v-slot="{ componentField }" name="hour">
            <FormItem>
              <FormLabel>{{ $t('globals.terms.time') }}</FormLabel>
              <Select v-bind="componentField">
                <FormControl><SelectTrigger><SelectValue /></SelectTrigger></FormControl>
                <SelectContent>
                  <SelectItem v-for="hour in 24" :key="hour" :value="String(hour - 1)">{{ String(hour - 1).padStart(2, '0') }}:00</SelectItem>
                </SelectContent>
              </Select>
            </FormItem>
          </FormField>
        </div>
        <p class="text-xs text-muted-foreground">
          {{ $t('report.schedule.timezone', { timezone: settings.settings['app.timezone'] }) }}
          <template v-if="form.values.frequency === 'monthly' && Number(form.values.month_day) > 28">{{ $t('report.schedule.shortMonths') }}</template>
        </p>

        <FormField v-slot="{ value, handleChange, meta }" name="recipient_ids">
          <FormItem>
            <FormLabel>{{ $t('globals.terms.recipient', 2) }}</FormLabel>
            <FormControl>
              <SelectAgentCombobox multiple exclude-ai-assistants :model-value="value" @update:model-value="(ids) => handleChange(ids, meta.validated)" />
            </FormControl>
            <FormDescription>{{ $t('report.save.sharedWithHint') }}</FormDescription>
            <FormMessage />
          </FormItem>
        </FormField>

        <FormField v-if="chats.enabled" v-slot="{ value, handleChange }" name="with_summary">
          <SwitchField
            :title="$t('ai.summaryNoteTitle')"
            :checked="value"
            @update:checked="handleChange"
          />
        </FormField>

        <DialogFooter class="gap-2 sm:justify-between sm:space-x-0">
          <div class="flex flex-wrap gap-2">
            <Button type="button" variant="outline" :is-loading="isSending" @click="sendTest">{{ $t('report.schedule.sendTest') }}</Button>
            <Button v-if="report.schedule" type="button" variant="ghost" :disabled="isSaving" @click="stop">{{ $t('report.schedule.stop') }}</Button>
          </div>
          <Button type="submit" :is-loading="isSaving">{{ $t('globals.messages.save') }}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { addDays, format } from 'date-fns'
import { z } from 'zod'
import { Button } from '@shared-ui/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@shared-ui/components/ui/dialog'
import { FormControl, FormDescription, FormField, FormItem, FormLabel, FormMessage } from '@shared-ui/components/ui/form'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import SelectAgentCombobox from '@main/components/combobox/SelectAgentCombobox.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useAppSettingsStore } from '@main/stores/appSettings'
import { useReportChatStore } from '@main/stores/reportChats'
import { useUserStore } from '@main/stores/user'

const FREQUENCIES = ['daily', 'weekly', 'monthly']
// 5 January 2026 is a Monday.
const WEEKDAYS = Array.from({ length: 7 }, (_, i) => format(addDays(new Date(2026, 0, 5), i), 'EEEE'))

const props = defineProps({
  report: { type: Object, required: true }
})
const emit = defineEmits(['saved'])
const open = defineModel('open', { type: Boolean, default: false })

const { t } = useI18n()
const emitter = useEmitter()
const settings = useAppSettingsStore()
const chats = useReportChatStore()
const userStore = useUserStore()
const isSaving = ref(false)
const isSending = ref(false)

const form = useForm({
  // The day fields of the other frequencies are hidden and still required.
  keepValuesOnUnmount: true,
  validationSchema: toTypedSchema(
    z.object({
      frequency: z.enum(FREQUENCIES),
      weekday: z.string(),
      month_day: z.string(),
      hour: z.string(),
      recipient_ids: z.array(z.string()).min(1, t('globals.messages.required')).max(100),
      with_summary: z.boolean()
    })
  ),
  initialValues: { frequency: 'weekly', weekday: '1', month_day: '1', hour: '9', recipient_ids: [], with_summary: false }
})

watch(
  open,
  (isOpen) => {
    if (!isOpen) return
    const { schedule } = props.report
    form.resetForm({
      values: {
        frequency: schedule?.frequency ?? 'weekly',
        weekday: String(schedule?.weekday ?? 1),
        month_day: String(schedule?.month_day ?? 1),
        hour: String(schedule?.hour ?? 9),
        recipient_ids: (schedule?.recipient_ids ?? [userStore.userID]).map(String),
        with_summary: schedule?.with_summary ?? chats.enabled
      }
    })
  },
  { immediate: true }
)

const toast = (description, variant) => emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description, ...(variant && { variant }) })

const onSubmit = form.handleSubmit(async (values) => {
  isSaving.value = true
  try {
    const { data } = await api.updateReportSchedule(props.report.id, {
      frequency: values.frequency,
      weekday: Number(values.weekday),
      month_day: Number(values.month_day),
      hour: Number(values.hour),
      recipient_ids: values.recipient_ids.map(Number),
      with_summary: values.with_summary
    })
    emit('saved', data.data.schedule)
    toast(t('globals.messages.savedSuccessfully'))
    open.value = false
  } catch (error) {
    toast(handleHTTPError(error).message, 'destructive')
  } finally {
    isSaving.value = false
  }
})

const stop = async () => {
  isSaving.value = true
  try {
    await api.deleteReportSchedule(props.report.id)
    emit('saved', null)
    toast(t('report.schedule.stopped'))
    open.value = false
  } catch (error) {
    toast(handleHTTPError(error).message, 'destructive')
  } finally {
    isSaving.value = false
  }
}

const sendTest = async () => {
  isSending.value = true
  try {
    await api.sendSavedReport(props.report.id, { with_summary: form.values.with_summary })
    toast(t('report.schedule.testSent', { email: userStore.email }))
  } catch (error) {
    toast(handleHTTPError(error).message, 'destructive')
  } finally {
    isSending.value = false
  }
}
</script>
