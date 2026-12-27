<template>
  <div v-if="ready && !store.enabled" class="flex h-full items-center justify-center p-6">
    <div class="max-w-md space-y-3 text-center">
      <h2 class="ui-heading">{{ $t('report.ask.offTitle') }}</h2>
      <p class="ui-description">{{ $t('report.ask.offDescription') }}</p>
      <Button v-if="can('ai:manage')" :as="RouterLink" to="/admin/ai/providers" variant="outline">{{ $t('report.ask.openSettings') }}</Button>
    </div>
  </div>
  <div v-else class="flex h-full min-h-0">
    <aside class="hidden w-64 shrink-0 flex-col gap-3 overflow-y-auto border-r border-border p-3 lg:flex">
      <Button :as="RouterLink" :to="{ name: 'reports-ask' }" variant="outline" class="justify-start">
        <SquarePen aria-hidden="true" />
        {{ $t('globals.messages.newChat') }}
      </Button>
      <AskHistory :current="chatID" @deleted="onDeleted" />
    </aside>
    <div class="flex min-w-0 flex-1 flex-col">
      <div class="flex items-center gap-2 border-b border-border px-4 py-2 lg:hidden">
        <Popover v-model:open="isHistoryOpen">
          <PopoverTrigger as-child>
            <Button type="button" variant="outline" size="sm"><History aria-hidden="true" />{{ $t('report.ask.history') }}</Button>
          </PopoverTrigger>
          <PopoverContent align="start" class="max-h-96 w-80 max-w-[calc(100vw-2rem)] overflow-y-auto p-2">
            <AskHistory :current="chatID" @select="isHistoryOpen = false" @deleted="onDeleted" />
          </PopoverContent>
        </Popover>
        <Button v-if="chatID" :as="RouterLink" :to="{ name: 'reports-ask' }" variant="outline" size="sm">
          <SquarePen aria-hidden="true" />
          {{ $t('globals.messages.newChat') }}
        </Button>
      </div>
      <AskChat v-model:chat-id="chatID" class="min-h-0 flex-1" />
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { History, SquarePen } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import AskChat from '@main/features/reports/AskChat.vue'
import AskHistory from '@main/features/reports/AskHistory.vue'
import { useReportChatStore } from '@main/stores/reportChats'
import { useUserStore } from '@main/stores/user'

const props = defineProps({
  id: { type: String, default: '' }
})

const router = useRouter()
const store = useReportChatStore()
const { can } = useUserStore()
const ready = ref(false)
const isHistoryOpen = ref(false)

// A new chat gets its ID with the first question.
const chatID = computed({
  get: () => Number(props.id) || 0,
  set: (id) => router.replace({ name: 'reports-ask', params: { id: id || undefined } })
})

const onDeleted = (id) => {
  if (id === chatID.value) chatID.value = 0
}

onMounted(async () => {
  await store.ensureChats()
  ready.value = true
})
</script>
