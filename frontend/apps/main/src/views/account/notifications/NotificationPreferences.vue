<template>
  <div class="h-full relative">
    <div class="flex flex-col space-y-5 max-w-2xl">
      <div class="space-y-1">
        <span class="sub-title">{{ $t('globals.terms.notification', 2) }}</span>
      </div>

      <Spinner v-if="isLoading" />

      <template v-else>
        <p v-if="!emailEnabled" class="text-muted-foreground text-xs">
          {{ $t('notification.emailChannelDisabled') }}
        </p>

        <div
          class="flex items-center justify-between gap-4 border border-border rounded-md px-4 py-3"
        >
          <div class="space-y-1">
            <p class="text-sm text-foreground">
              {{ $t('globals.terms.browserNotification', 2) }}
            </p>
            <p v-if="browserPushDescription" class="text-xs text-muted-foreground">
              {{ browserPushDescription }}
            </p>
          </div>
          <DotLoader
            v-if="isUpdatingBrowserPush"
            role="status"
            :aria-label="$t('globals.terms.loading')"
          />
          <Switch
            v-else
            :checked="pushNotifications.enabled.value"
            :disabled="
              !pushNotifications.secure.value ||
              !pushNotifications.supported.value ||
              pushNotifications.permission.value === 'denied' ||
              !vapidPublicKey
            "
            :aria-label="$t('globals.terms.browserNotification', 2)"
            @update:checked="updateBrowserPush"
          />
        </div>

        <div class="space-y-2">
          <Button
            variant="outline"
            size="sm"
            :disabled="isTestingPush"
            @click="sendTestPush"
          >
            <DotLoader v-if="isTestingPush" class="mr-2" />
            {{ $t('notification.browserPush.test') }}
          </Button>
          <div v-if="testMessage || testResults" role="status" class="space-y-1 text-xs">
            <p v-if="testMessage" class="text-destructive">{{ testMessage }}</p>
            <template v-if="currentResult">
              <p v-if="currentResult.sent" class="text-muted-foreground">
                {{ $t('notification.browserPush.testSent') }}
              </p>
              <p v-else class="text-destructive">{{ currentResult.error }}</p>
            </template>
            <template v-if="otherResults.length">
              <p class="text-muted-foreground font-medium pt-1">
                {{ $t('notification.browserPush.testOtherDevices') }}
              </p>
              <p
                v-for="(result, index) in otherResults"
                :key="index"
                :class="result.sent ? 'text-muted-foreground' : 'text-destructive'"
              >
                {{ result.service }}:
                {{ result.sent ? $t('notification.browserPush.testDelivered') : result.error }}
              </p>
            </template>
          </div>
        </div>

        <div class="border border-border rounded-md divide-y divide-border">
          <div
            class="grid grid-cols-3 items-center px-4 py-2 text-xs font-medium text-muted-foreground sm:grid-cols-[minmax(0,1fr)_repeat(3,5rem)]"
          >
            <div class="hidden sm:block" />
            <div v-for="channel in channels" :key="channel.key" class="text-center">
              {{ $t(channel.labelKey) }}
            </div>
          </div>

          <div
            v-for="row in rows"
            :key="row.type"
            class="grid grid-cols-3 items-center gap-y-3 px-4 py-3 sm:grid-cols-[minmax(0,1fr)_repeat(3,5rem)]"
          >
            <div class="col-span-3 min-w-0 sm:col-span-1 sm:pr-4">
              <p class="text-sm text-foreground">{{ typeLabel(row.type) }}</p>
            </div>
            <div v-for="channel in channels" :key="channel.key" class="flex justify-center">
              <Switch
                :checked="row[channel.key]"
                :disabled="
                  (channel.key === 'email' && !emailEnabled) ||
                  pendingUpdates.has(preferenceKey(row.type, channel.key))
                "
                :aria-label="
                  $t('notification.channelToggleLabel', {
                    channel: $t(channel.labelKey),
                    type: typeLabel(row.type)
                  })
                "
                @update:checked="update(row, channel.key, $event)"
              />
            </div>
          </div>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Switch } from '@shared-ui/components/ui/switch'
import { Button } from '@shared-ui/components/ui/button'
import { DotLoader } from '@shared-ui/components/ui/loader'
import { Spinner } from '@shared-ui/components/ui/spinner'
import { useEmitter } from '@/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'
import api from '@/api'
import { usePushNotifications } from '@/composables/usePushNotifications'

const { t } = useI18n()
const emitter = useEmitter()
const rows = ref([])
const isLoading = ref(true)
const emailEnabled = ref(true)
const vapidPublicKey = ref('')
const pendingUpdates = ref(new Set())
const isUpdatingBrowserPush = ref(false)
const isTestingPush = ref(false)
const testMessage = ref('')
const testResults = ref(null)
const pushNotifications = usePushNotifications()

const channels = [
  { key: 'in_app', labelKey: 'globals.terms.inApp' },
  { key: 'email', labelKey: 'globals.terms.email' },
  { key: 'push', labelKey: 'globals.terms.browser' }
]

const typeLabels = {
  assignment: 'notification.type.assignment',
  mention: 'notification.type.mention',
  conversation_reopened: 'notification.type.conversationReopened',
  new_reply: 'notification.type.newReply',
  new_reply_participating: 'notification.type.newReplyParticipating',
  unassigned_message: 'notification.type.unassignedMessage',
  sla_first_response_warning: 'notification.type.slaFirstResponseWarning',
  sla_first_response_breach: 'notification.type.slaFirstResponseBreach',
  sla_next_response_warning: 'notification.type.slaNextResponseWarning',
  sla_next_response_breach: 'notification.type.slaNextResponseBreach',
  sla_resolution_warning: 'notification.type.slaResolutionWarning',
  sla_resolution_breach: 'notification.type.slaResolutionBreach'
}

const typeLabel = (type) => (typeLabels[type] ? t(typeLabels[type]) : type)
const preferenceKey = (type, channel) => `${type}:${channel}`

const fetchPreferences = async () => {
  try {
    const { data } = await api.getNotificationPreferences()
    emailEnabled.value = data.data.email_enabled
    vapidPublicKey.value = data.data.vapid_public_key
    await pushNotifications.refresh(vapidPublicKey.value, data.data.push_endpoints)
    const byType = {}
    for (const pref of data.data.preferences) {
      byType[pref.notification_type] ??= { type: pref.notification_type }
      byType[pref.notification_type][pref.channel] = pref.enabled
    }
    rows.value = Object.values(byType)
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isLoading.value = false
  }
}

const isAppleMobile = () =>
  typeof navigator !== 'undefined' && /iPhone|iPad|iPod/.test(navigator.userAgent || '')

const browserPushDescription = computed(() => {
  if (!pushNotifications.secure.value) return t('notification.browserPush.insecure')
  if (!pushNotifications.supported.value) {
    return isAppleMobile()
      ? t('notification.browserPush.iosHint')
      : t('notification.browserPush.unsupported')
  }
  if (pushNotifications.permission.value === 'denied') return t('notification.browserPush.blocked')
  if (!vapidPublicKey.value) return t('notification.browserPush.unavailable')
  return ''
})

const currentResult = computed(() => testResults.value?.find((result) => result.current))
const otherResults = computed(() => testResults.value?.filter((result) => !result.current) || [])

// Checks this browser first, then asks the server to send a notification to every subscribed device.
const sendTestPush = async () => {
  if (isTestingPush.value) return
  testMessage.value = ''
  testResults.value = null
  if (browserPushDescription.value) {
    testMessage.value = browserPushDescription.value
    return
  }
  if (pushNotifications.permission.value !== 'granted') {
    testMessage.value = t('notification.browserPush.notAllowed')
    return
  }
  if (!pushNotifications.enabled.value) {
    testMessage.value = t('notification.browserPush.notSubscribed')
    return
  }
  try {
    isTestingPush.value = true
    testResults.value = await pushNotifications.sendTest()
  } catch (error) {
    testMessage.value = handleHTTPError(error).message
  } finally {
    isTestingPush.value = false
  }
}

const updateBrowserPush = async (value) => {
  if (isUpdatingBrowserPush.value) return

  try {
    isUpdatingBrowserPush.value = true
    if (value) {
      const granted = await pushNotifications.enable(vapidPublicKey.value)
      if (!granted) {
        emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
          variant: 'destructive',
          description: t('notification.browserPush.blocked')
        })
      }
    } else {
      await pushNotifications.disable()
    }
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isUpdatingBrowserPush.value = false
  }
}

const update = async (row, channel, value) => {
  const key = preferenceKey(row.type, channel)
  if (pendingUpdates.value.has(key)) return

  const previous = row[channel]
  row[channel] = value
  pendingUpdates.value.add(key)
  try {
    await api.updateNotificationPreferences([
      { notification_type: row.type, channel, enabled: value }
    ])
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('globals.messages.savedSuccessfully')
    })
  } catch (error) {
    row[channel] = previous
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    pendingUpdates.value.delete(key)
  }
}

onMounted(fetchPreferences)
</script>
