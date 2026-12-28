<template>
  <div class="flex items-start gap-4 sm:items-center">
    <AvatarUpload
      compact
      :src="contact.avatar_url || ''"
      :initials="getInitials(contact.first_name, contact.last_name)"
      :label="t('globals.messages.upload')"
      :disabled="loading"
      @upload="(file) => emit('upload', file)"
      @remove="emit('remove')"
    />
    <div class="min-w-0 flex-1 space-y-1.5">
      <div class="flex flex-wrap items-center gap-2">
        <h2 class="ui-display-heading min-w-0 [overflow-wrap:anywhere]">
          {{ contact.first_name }} {{ contact.last_name }}
        </h2>
        <Badge v-if="contact.type" variant="secondary">
          {{ contact.type === 'visitor' ? t('contact.type.visitor') : t('contact.type.contact') }}
        </Badge>
        <Badge v-if="!contact.enabled" variant="destructive" class="gap-1">
          <ShieldOffIcon size="12" aria-hidden="true" />
          {{ t('globals.terms.blocked') }}
        </Badge>
        <DropdownMenu v-if="canOpenActionsMenu">
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="ghost" size="icon" class="h-7 w-7">
              <MoreVerticalIcon class="h-4 w-4" aria-hidden="true" />
              <span class="sr-only">{{ t('globals.terms.openMenu') }}</span>
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" class="w-[200px]">
            <DropdownMenuItem
              v-if="userStore.can('contacts:block')"
              class="cursor-pointer"
              @click="emit('toggleBlock')"
            >
              <ShieldOffIcon v-if="contact.enabled" class="mr-2" size="15" />
              <ShieldCheckIcon v-else class="mr-2" size="15" />
              {{ t(contact.enabled ? 'globals.messages.block' : 'globals.messages.unblock') }}
            </DropdownMenuItem>
            <DropdownMenuItem
              v-if="userStore.can('contacts:export')"
              class="cursor-pointer"
              @click="emit('export')"
            >
              <DownloadIcon class="mr-2" size="15" />
              {{ t('globals.messages.exportData') }}
            </DropdownMenuItem>
            <template v-if="userStore.can('contacts:delete')">
              <DropdownMenuSeparator />
              <DropdownMenuItem class="cursor-pointer text-destructive" @click="emit('delete')">
                <Trash2Icon class="mr-2" size="15" />
                {{ t('contact.deleteContact') }}
              </DropdownMenuItem>
            </template>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <ContactFacts v-if="reachFacts.length" :items="reachFacts" class="text-sm text-foreground" />
      <ContactFacts :items="recordFacts" class="text-xs text-muted-foreground" />
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { format } from 'date-fns'
import { useI18n } from 'vue-i18n'
import {
  CalendarIcon,
  DownloadIcon,
  GlobeIcon,
  IdCardIcon,
  MailIcon,
  MoreVerticalIcon,
  PhoneIcon,
  ShieldCheckIcon,
  ShieldOffIcon,
  Trash2Icon
} from 'lucide-vue-next'
import { AvatarUpload } from '@shared-ui/components/ui/avatar'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import countries from '@shared-ui/constants/countries.js'
import { getInitials } from '@shared-ui/utils/string'
import WhatsAppIcon from '@main/components/icons/WhatsAppIcon.vue'
import { useUserStore } from '@main/stores/user'
import ContactFacts from './ContactFacts.vue'

const props = defineProps({
  contact: { type: Object, required: true },
  loading: { type: Boolean, default: false }
})
const emit = defineEmits(['upload', 'remove', 'toggleBlock', 'export', 'delete'])

const { t } = useI18n()
const userStore = useUserStore()

const canOpenActionsMenu = computed(
  () =>
    userStore.can('contacts:block') ||
    userStore.can('contacts:export') ||
    userStore.can('contacts:delete')
)

const findCountry = (code) => countries.find((country) => country.iso_2 === code)
const phone = computed(() => {
  const { phone_number: number, phone_number_country_code: code } = props.contact
  if (!number || number.startsWith('+')) return number
  return [findCountry(code)?.calling_code, number].filter(Boolean).join(' ')
})
const countryName = computed(
  () => findCountry(props.contact.country)?.name || props.contact.country
)
const username = computed(() => props.contact.meta?.whatsapp_username)

// A WhatsApp identifier is a phone number in digits, or an ID that WhatsApp assigns.
const identities = computed(() =>
  (props.contact.channel_identities || []).map(({ channel, identifier }) => {
    const isWhatsApp = channel === 'whatsapp'
    const isPhone = isWhatsApp && /^\d+$/.test(identifier)
    return {
      icon: isWhatsApp ? WhatsAppIcon : IdCardIcon,
      label: isWhatsApp ? t('globals.terms.whatsapp') : channel,
      text: isPhone ? `+${identifier}` : identifier,
      isPhone
    }
  })
)

// The first line holds what an agent uses to reach the contact. The second holds record details.
const reachFacts = computed(() =>
  [
    { icon: MailIcon, label: t('globals.terms.email'), text: props.contact.email },
    { icon: PhoneIcon, label: t('globals.terms.phoneNumber'), text: phone.value },
    {
      icon: WhatsAppIcon,
      label: t('globals.terms.whatsapp'),
      text: username.value && `@${username.value}`
    },
    ...identities.value.filter((identity) => identity.isPhone)
  ].filter((item) => item.text)
)
const recordFacts = computed(() =>
  [
    { icon: GlobeIcon, label: t('globals.terms.country'), text: countryName.value },
    {
      icon: IdCardIcon,
      label: t('globals.terms.contactExternalId'),
      text: props.contact.external_user_id
    },
    ...identities.value.filter((identity) => !identity.isPhone),
    {
      icon: CalendarIcon,
      label: t('globals.terms.createdOn'),
      text: `${t('globals.terms.createdOn')} ${format(new Date(props.contact.created_at), 'd MMM yyyy')}`
    }
  ].filter((item) => item.text)
)
</script>
