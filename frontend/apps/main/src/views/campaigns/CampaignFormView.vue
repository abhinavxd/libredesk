<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] max-w-6xl">
      <div class="grid gap-8 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div class="space-y-6">
          <div class="space-y-1">
            <label class="text-sm font-medium" for="campaign-name">{{ $t('globals.terms.name') }}</label>
            <Input id="campaign-name" v-model="form.name" maxlength="140" data-testid="campaign-name" />
          </div>

          <div class="grid gap-4 md:grid-cols-2">
            <div class="space-y-1">
              <label class="text-sm font-medium">{{ $t('campaign.form.inbox') }}</label>
              <Select v-model="form.inbox_id">
                <SelectTrigger data-testid="campaign-inbox"><SelectValue :placeholder="$t('campaign.form.pickInbox')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="i in inboxes" :key="i.id" :value="String(i.id)">{{ i.name }}</SelectItem>
                </SelectContent>
              </Select>
              <p v-if="!inboxes.length && loaded" class="text-xs text-muted-foreground">{{ $t('campaign.form.noInboxes') }}</p>
            </div>
            <div class="space-y-1">
              <label class="text-sm font-medium">{{ $t('campaign.form.template') }}</label>
              <Select v-model="form.template_id" :disabled="!form.inbox_id">
                <SelectTrigger data-testid="campaign-template"><SelectValue :placeholder="$t('campaign.form.pickTemplate')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="tm in templates" :key="tm.id" :value="String(tm.id)">
                    {{ tm.name }} <span class="text-muted-foreground">· {{ tm.language }}</span>
                  </SelectItem>
                </SelectContent>
              </Select>
              <p v-if="form.inbox_id && templatesLoaded && !templates.length" class="text-xs text-muted-foreground">
                {{ $t('campaign.form.noTemplates') }}
              </p>
            </div>
          </div>

          <div v-if="params.length" class="space-y-3">
            <div>
              <div class="ui-heading">{{ $t('campaign.form.params') }}</div>
              <p class="text-xs text-muted-foreground">
                {{ $t('campaign.form.paramsHint') }} <code>{{ fallbackExample }}</code>
              </p>
            </div>
            <div v-for="p in params" :key="p.key" class="space-y-1">
              <label class="text-sm" :for="'param-' + p.key">
                {{ $t(`campaign.form.part.${p.part}`) }} <code class="text-xs">{{ p.part === 'button' ? p.name : braces(p.name) }}</code>
              </label>
              <div class="flex gap-2">
                <Input
                  :id="'param-' + p.key"
                  v-model="form.template_params[p.key]"
                  :data-testid="'param-' + p.key"
                  class="font-mono text-sm"
                />
                <DropdownMenu>
                  <DropdownMenuTrigger as-child>
                    <Button variant="outline" size="sm" class="shrink-0">
                      <Braces class="h-4 w-4 mr-1" />{{ $t('campaign.form.insertVariable') }}
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem v-for="v in variables" :key="v.value" @select="insert(p.key, v.value)">
                      {{ v.label }} <span class="ml-auto pl-4 text-xs text-muted-foreground font-mono">{{ v.value }}</span>
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
              <p v-if="unknownVariables(form.template_params[p.key]).length" class="text-xs text-destructive">
                {{ $t('campaign.error.unknownVariable', { variable: unknownVariables(form.template_params[p.key])[0] }) }}
              </p>
            </div>
          </div>

          <div class="grid gap-4 md:grid-cols-2">
            <div class="space-y-1">
              <label class="text-sm font-medium">{{ $t('campaign.form.segment') }}</label>
              <Select v-model="form.segment_id">
                <SelectTrigger data-testid="campaign-segment"><SelectValue :placeholder="$t('campaign.form.pickSegment')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="s in segments" :key="s.id" :value="String(s.id)">{{ s.name }}</SelectItem>
                </SelectContent>
              </Select>
              <p v-if="loaded && !segments.length" class="text-xs text-muted-foreground">
                <router-link :to="{ name: 'campaign-segment-new' }" class="underline">{{ $t('campaign.form.noSegments') }}</router-link>
              </p>
            </div>
            <div class="space-y-1">
              <label class="text-sm font-medium">{{ $t('campaign.form.consentMode') }}</label>
              <Select v-model="form.consent_mode">
                <SelectTrigger data-testid="campaign-consent"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="granted">{{ $t('campaign.form.consentGranted') }}</SelectItem>
                  <SelectItem value="not_revoked">{{ $t('campaign.form.consentNotRevoked') }}</SelectItem>
                </SelectContent>
              </Select>
              <p class="text-xs text-muted-foreground">
                {{ form.consent_mode === 'granted' ? $t('campaign.form.consentGrantedHint') : $t('campaign.form.consentNotRevokedHint') }}
              </p>
            </div>
          </div>

          <div class="space-y-1 max-w-xs">
            <label class="text-sm font-medium" for="campaign-rate">{{ $t('campaign.form.rate') }}</label>
            <Input id="campaign-rate" v-model.number="form.rate_per_minute" type="number" min="1" :max="MAX_RATE" data-testid="campaign-rate" />
            <p class="text-xs text-muted-foreground">{{ $t('campaign.form.rateHint') }}</p>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <Button :disabled="!canSave || saving" data-testid="campaign-save" @click="save">
              {{ $t('campaign.form.saveDraft') }}
            </Button>
            <Button variant="ghost" as-child>
              <router-link :to="cancelTo">{{ $t('globals.messages.cancel') }}</router-link>
            </Button>
          </div>
        </div>

        <!-- Summary: what the contacts will read and who gets it -->
        <aside class="space-y-4">
          <div class="space-y-2">
            <div class="ui-heading">{{ $t('campaign.form.preview') }}</div>
            <div class="rounded-lg bg-[#e7f5e4] dark:bg-emerald-950 p-3 text-sm whitespace-pre-wrap" data-testid="campaign-preview">
              <div v-if="template?.header_type === 'TEXT'" class="font-semibold mb-1">{{ headerPreview }}</div>
              <template v-if="template">{{ preview }}</template>
              <span v-else class="text-muted-foreground">{{ $t('campaign.form.previewEmpty') }}</span>
              <div v-if="template?.footer_content" class="mt-1 text-xs text-muted-foreground">{{ template.footer_content }}</div>
            </div>
            <p class="text-xs text-muted-foreground">{{ $t('campaign.form.previewSample') }}</p>
          </div>

          <div v-if="form.segment_id" class="space-y-2 rounded-md border p-3 text-sm" data-testid="campaign-reach">
            <div class="ui-heading">{{ $t('campaign.form.reach') }}</div>
            <template v-if="reach">
              <div class="flex justify-between"><span>{{ $t('campaign.form.reachSegment') }}</span><span class="tabular-nums">{{ reach.total }}</span></div>
              <div class="flex justify-between"><span>{{ $t('campaign.form.reachWhatsApp') }}</span><span class="tabular-nums">{{ reach.with_whatsapp }}</span></div>
              <div class="flex justify-between font-medium">
                <span>{{ $t('campaign.form.reachEligible') }}</span><span class="tabular-nums" data-testid="campaign-eligible">{{ reach.eligible }}</span>
              </div>
              <p v-if="reach.eligible" class="text-xs text-muted-foreground">
                {{ $t('campaign.form.duration', { minutes: durationMinutes(reach.eligible, form.rate_per_minute) }) }}
              </p>
            </template>
            <span v-else class="text-muted-foreground">…</span>
          </div>
        </aside>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDebounceFn } from '@vueuse/core'
import { Braces } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import {
  MAX_RATE,
  VARIABLES,
  durationMinutes,
  emptyForm,
  fromCampaign,
  paramsComplete,
  previewBody,
  renderValue,
  sendableTemplates,
  templateParams,
  toPayload,
  unknownVariables
} from '@/features/campaigns/campaign.js'
import api from '@main/api'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const emitter = useEmitter()

const id = computed(() => (route.params.id ? Number(route.params.id) : 0))
const form = ref(emptyForm())
const inboxes = ref([])
const templates = ref([])
const segments = ref([])
const attributes = ref([])
const reach = ref(null)
const loaded = ref(false)
const templatesLoaded = ref(false)
const saving = ref(false)

const toast = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })

const template = computed(() => templates.value.find((tm) => String(tm.id) === form.value.template_id) || null)
const params = computed(() => templateParams(template.value))

const braces = (name) => `{{${name}}}`
const fallbackExample = computed(() => `{{first_name|${t('campaign.form.fallbackWord')}}}`)

const variables = computed(() => [
  ...VARIABLES.map((v) => ({ value: `{{${v}}}`, label: t(`campaign.variable.${v}`) })),
  ...attributes.value.map((a) => ({ value: `{{attr.${a.key}}}`, label: a.name }))
])

// A sample contact for the preview.
const sample = computed(() => ({
  first_name: 'Ana',
  last_name: 'García',
  email: 'ana@example.com',
  phone: '+34600112233',
  country: 'ES',
  attributes: {}
}))
const preview = computed(() => previewBody(template.value, form.value.template_params, sample.value))
const headerPreview = computed(() =>
  (template.value?.header_content || '').replace(/\{\{([A-Za-z0-9_]+)\}\}/g, (m, n) =>
    renderValue(form.value.template_params[`header:${n}`], sample.value) || m
  )
)

const canSave = computed(
  () =>
    form.value.name.trim() &&
    form.value.inbox_id &&
    form.value.segment_id &&
    template.value &&
    paramsComplete(template.value, form.value.template_params) &&
    form.value.rate_per_minute >= 1 &&
    form.value.rate_per_minute <= MAX_RATE
)

const cancelTo = computed(() =>
  id.value ? { name: 'campaign-detail', params: { id: id.value } } : { name: 'campaign-list' }
)

const insert = (key, value) => {
  const cur = form.value.template_params[key] || ''
  form.value.template_params[key] = cur ? `${cur} ${value}` : value
}

const loadTemplates = async () => {
  templatesLoaded.value = false
  templates.value = []
  if (!form.value.inbox_id) return
  try {
    const { data } = await api.getWhatsAppTemplates(Number(form.value.inbox_id))
    templates.value = sendableTemplates(data.data)
  } catch (error) {
    toast(error)
  } finally {
    templatesLoaded.value = true
  }
}

const loadReach = useDebounceFn(async () => {
  if (!form.value.segment_id) return
  try {
    const { data } = await api.getCampaignReach({
      segment_id: Number(form.value.segment_id),
      consent_mode: form.value.consent_mode
    })
    reach.value = data.data
  } catch (error) {
    toast(error)
  }
}, 300)

watch(
  () => form.value.inbox_id,
  async (v, old) => {
    if (old !== undefined && v !== old) form.value.template_id = ''
    await loadTemplates()
  }
)
watch(
  () => form.value.template_id,
  () => {
    // Keep only the template's parameters.
    const keep = {}
    for (const p of params.value) keep[p.key] = form.value.template_params[p.key] || ''
    form.value.template_params = keep
  }
)
watch(
  () => [form.value.segment_id, form.value.consent_mode],
  () => {
    reach.value = null
    loadReach()
  }
)

const save = async () => {
  saving.value = true
  try {
    const payload = toPayload(form.value)
    const { data } = id.value ? await api.updateCampaign(id.value, payload) : await api.createCampaign(payload)
    router.push({ name: 'campaign-detail', params: { id: data.data.id } })
  } catch (error) {
    toast(error)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const [ib, sg, at] = await Promise.all([
      api.getInboxes(),
      api.getSegments(),
      api.getCustomAttributes('contact')
    ])
    inboxes.value = (ib.data.data || []).filter((i) => i.channel === 'whatsapp' && i.enabled)
    segments.value = sg.data.data || []
    attributes.value = at.data.data || []
    if (id.value) {
      const { data } = await api.getCampaign(id.value)
      if (data.data.status !== 'draft') {
        router.replace({ name: 'campaign-detail', params: { id: id.value } })
        return
      }
      // Set the inbox first so its watcher does not clear the template.
      const f = fromCampaign(data.data)
      form.value.inbox_id = f.inbox_id
      await loadTemplates()
      form.value = f
    } else if (inboxes.value.length === 1) {
      form.value.inbox_id = String(inboxes.value[0].id)
    }
  } catch (error) {
    toast(error)
  } finally {
    loaded.value = true
  }
})
</script>
