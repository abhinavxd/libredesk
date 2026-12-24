<template>
  <HelpPopover :label="t('globals.terms.variable', 2)" @update:open="onOpen">
    <div class="space-y-2">
      <h3 class="ui-subheading">{{ t('globals.terms.variable', 2) }}</h3>
      <Input
        v-model="query"
        type="search"
        :placeholder="t('globals.terms.search')"
        :aria-label="t('globals.terms.search')"
        @keydown.enter.prevent
      />
      <div class="max-h-72 overflow-y-auto overscroll-contain">
        <div
          v-for="variable in variables"
          :key="variable"
          class="flex items-center justify-between gap-2 rounded-md px-1 py-0.5 hover:bg-accent"
        >
          <code class="select-all text-xs [overflow-wrap:anywhere]">{{ variable }}</code>
          <CopyButton
            :text="variable"
            :aria-label="`${t('globals.terms.copy')} ${variable}`"
            class="shrink-0"
          />
        </div>
        <p v-if="!variables.length" class="py-3 text-center text-sm text-muted-foreground">
          {{ t('globals.messages.noResultsFound') }}
        </p>
      </div>
    </div>
  </HelpPopover>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import HelpPopover from '@main/components/HelpPopover.vue'
import CopyButton from '@main/components/button/CopyButton.vue'
import { useCustomAttributeStore } from '@main/stores/customAttributes'
import { Input } from '@shared-ui/components/ui/input'
import { formatTemplateVariables } from '@shared-ui/utils/string'

const props = defineProps({
  automation: Boolean,
  outgoing: Boolean,
  templateName: String
})

const { t } = useI18n()
const attributes = useCustomAttributeStore()
const query = ref('')

const personFields = ['FirstName', 'LastName', 'FullName', 'Email']
const conversationFields = [
  'ReferenceNumber',
  'Subject',
  'Status',
  'Priority',
  'UUID',
  'Tags',
  'CreatedAt',
  'ResolvedAt',
  'ClosedAt',
  'SLAPolicyName',
  'NextSLADeadlineAt',
  'FirstResponseDueAt',
  'NextResponseDueAt',
  'ResolutionDueAt'
]

const fields = (object, names) => names.map((name) => `.${object}.${name}`)

// API keys can contain punctuation that Go templates reject in dotted paths.
const customFields = (object, options) =>
  options.map(({ key }) => `index .${object}.CustomAttributes ${JSON.stringify(key)}`)

// Only show fields that the selected message or notification receives.
const variables = computed(() => {
  const name = props.outgoing ? undefined : props.templateName
  const sla = name === 'SLA breach warning' || name === 'SLA breached'
  const paths = [
    ...fields('Contact', [
      ...personFields,
      'PhoneNumber',
      'PhoneNumberCountryCode',
      'Country',
      'ExternalUserID'
    ]),
    ...fields('Conversation', conversationFields),
    ...fields('Conversation.Assignee', personFields),
    '.Conversation.AssignedTeam.Name',
    ...customFields('Contact', attributes.contactAttributeOptions),
    ...customFields('Conversation', attributes.conversationAttributeOptions),
    ...fields('Inbox', ['Name', 'Channel', 'Email', 'ReplyTo']),
    ...fields('Recipient', personFields)
  ]

  if (!props.automation && !sla && name !== 'Conversation assigned') {
    paths.push(...fields('Author', personFields))
  }
  if (!name) paths.push('.Conversation.PortalURL')
  if (sla) paths.push('.SLA.Metric', name === 'SLA breached' ? '.SLA.OverdueBy' : '.SLA.DueIn')
  if (name === 'CSAT request') paths.push('.CSATLink', '.CSATUUID')
  if (name === 'Mentioned in conversation') paths.push(...fields('MentionedBy', personFields))
  if (
    [
      'New reply from contact',
      'New reply on participating conversation',
      'Conversation reopened',
      'Mentioned in conversation'
    ].includes(name)
  ) {
    paths.push('.Message.UUID', '.Message.Content')
  }

  const expressions = paths.map((path) => formatTemplateVariables([path]))
  expressions.push('{{ .Conversation.NextSLADeadlineAt.Format "02 January 2006" }}')
  if (props.outgoing) {
    expressions.push(
      '{{ template "content" . }}',
      '{{ .IsAIComposed }}',
      '{{ .IsContinuityEmail }}',
      '{{ range .PreviousMessages }}{{ .CreatedAt }} {{ .SenderName }}: {{ .Content }}{{ end }}'
    )
  }
  const search = query.value.trim().toLowerCase()
  return expressions.filter((expression) => expression.toLowerCase().includes(search))
})

const onOpen = (open) => {
  if (open) {
    query.value = ''
    attributes.refreshCustomAttributes()
  }
}
</script>
