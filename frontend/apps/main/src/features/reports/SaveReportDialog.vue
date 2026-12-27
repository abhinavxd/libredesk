<template>
  <Dialog :open="Boolean(report)" @update:open="(value) => !value && emit('close')">
    <DialogContent class="sm:max-w-md">
      <DialogHeader>
        <DialogTitle>{{ title }}</DialogTitle>
        <DialogDescription>{{ $t('report.save.description') }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-5" @submit="onSubmit">
        <FormField v-slot="{ componentField }" name="name" :validate-on-blur="false">
          <FormItem>
            <FormLabel>{{ $t('globals.terms.name') }}</FormLabel>
            <FormControl><Input type="text" maxlength="140" v-bind="componentField" /></FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-slot="{ componentField }" name="visibility">
          <FormItem>
            <FormLabel>{{ $t('globals.terms.visibility') }}</FormLabel>
            <Select v-bind="componentField">
              <FormControl><SelectTrigger><SelectValue /></SelectTrigger></FormControl>
              <SelectContent>
                <SelectItem v-for="value in visibilities" :key="value" :value="value">{{ $t(VISIBILITY_LABELS[value]) }}</SelectItem>
              </SelectContent>
            </Select>
            <FormDescription>
              {{ $t(form.values.visibility === 'user' && report?.id && (report.schedule || report.frequency) ? 'report.save.emailedHint' : 'report.save.sharedWithHint') }}
            </FormDescription>
            <FormMessage />
          </FormItem>
        </FormField>
        <FormField v-if="form.values.visibility === 'team'" v-slot="{ value, handleChange, meta }" name="team_id">
          <FormItem>
            <FormLabel>{{ $t('globals.terms.team') }}</FormLabel>
            <FormControl>
              <SelectTeamCombobox v-if="manages" :model-value="value" @update:model-value="(id) => handleChange(id, meta.validated)" />
              <Select v-else :model-value="value" @update:model-value="(id) => handleChange(id, meta.validated)">
                <SelectTrigger :aria-label="$t('globals.terms.team')"><SelectValue :placeholder="$t('placeholders.selectTeam')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="team in userStore.teams" :key="team.id" :value="String(team.id)">{{ team.name }}</SelectItem>
                </SelectContent>
              </Select>
            </FormControl>
            <FormMessage />
          </FormItem>
        </FormField>
        <DialogFooter>
          <Button type="button" variant="outline" @click="emit('close')">{{ $t('globals.messages.cancel') }}</Button>
          <Button type="submit" :is-loading="isSaving">{{ $t('globals.messages.save') }}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useForm } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { z } from 'zod'
import { Button } from '@shared-ui/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@shared-ui/components/ui/dialog'
import { FormControl, FormDescription, FormField, FormItem, FormLabel, FormMessage } from '@shared-ui/components/ui/form'
import { Input } from '@shared-ui/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'
import SelectTeamCombobox from '@main/components/combobox/SelectTeamCombobox.vue'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useUserStore } from '@main/stores/user'
import { VISIBILITY_LABELS } from './cards'

const props = defineProps({
  // The report to create, or to update when it has an ID. The dialog is open while it is set.
  report: { type: Object, default: null },
  title: { type: String, required: true }
})
const emit = defineEmits(['close', 'saved'])

const { t } = useI18n()
const emitter = useEmitter()
const userStore = useUserStore()
const isSaving = ref(false)

const manages = computed(() => userStore.can('reports:manage'))
// Someone else's report would disappear for the person making it private.
const isOwn = computed(() => !props.report?.id || props.report.user_id === Number(userStore.userID))
const visibilities = computed(() => [
  ...(isOwn.value ? ['user'] : []),
  ...(manages.value || userStore.teams.length ? ['team'] : []),
  ...(manages.value ? ['all'] : [])
])

const form = useForm({
  validationSchema: toTypedSchema(
    z
      .object({
        name: z.string({ required_error: t('globals.messages.required') }).trim().min(1, t('globals.messages.required')).max(140),
        visibility: z.enum(['user', 'team', 'all']),
        team_id: z.string().optional()
      })
      .refine(({ visibility, team_id }) => visibility !== 'team' || team_id, { message: t('globals.messages.required'), path: ['team_id'] })
  )
})

watch(
  () => props.report,
  (report) => {
    if (!report) return
    form.resetForm({
      values: { name: report.name ?? '', visibility: report.visibility ?? 'user', team_id: report.team_id ? String(report.team_id) : undefined }
    })
  },
  { immediate: true }
)

const onSubmit = form.handleSubmit(async ({ name, visibility, team_id }) => {
  const { id, filters, cards } = props.report
  const data = { name, visibility, team_id: visibility === 'team' ? Number(team_id) : null, filters, cards }
  isSaving.value = true
  try {
    const response = id ? await api.updateSavedReport(id, data) : await api.createSavedReport(data)
    emit('saved', response.data.data)
    emit('close')
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    isSaving.value = false
  }
})
</script>
