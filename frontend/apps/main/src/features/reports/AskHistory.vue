<template>
  <nav :aria-label="$t('report.ask.history')">
    <p v-if="!store.chats.length" class="px-2 py-1.5 text-sm text-muted-foreground">{{ $t('globals.messages.noResultsFound') }}</p>
    <ul v-else class="space-y-0.5">
      <li v-for="chat in store.chats" :key="chat.id" class="group flex items-center gap-1">
        <Button
          :as="RouterLink"
          :to="{ name: 'reports-ask', params: { id: chat.id } }"
          :variant="chat.id === current ? 'secondary' : 'ghost'"
          size="sm"
          class="min-w-0 flex-1 justify-start font-normal"
          :title="chat.title"
          @click="emit('select')"
        >
          <span class="truncate">{{ chat.title }}</span>
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          class="size-8 shrink-0 text-muted-foreground can-hover:opacity-0 can-hover:focus-visible:opacity-100 can-hover:group-hover:opacity-100"
          :aria-label="$t('report.ask.deleteChat', { title: chat.title })"
          @click="askToDelete(chat)"
        >
          <Trash2 aria-hidden="true" />
        </Button>
      </li>
    </ul>
    <DeleteDialog
      :open="isDeleting"
      :description="$t('report.ask.deleteConfirmation')"
      :remove="remove"
      @close="isDeleting = false"
      @deleted="(id) => emit('deleted', id)"
    />
  </nav>
</template>

<script setup>
import { ref } from 'vue'
import { RouterLink } from 'vue-router'
import { Trash2 } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { useReportChatStore } from '@main/stores/reportChats'
import DeleteDialog from './DeleteDialog.vue'

defineProps({
  current: { type: Number, default: 0 }
})
const emit = defineEmits(['select', 'deleted'])

const store = useReportChatStore()
const isDeleting = ref(false)
// Stays set after the dialog closes, since the dialog closes before it deletes.
const toDelete = ref(null)

const askToDelete = (chat) => {
  toDelete.value = chat
  isDeleting.value = true
}
const remove = async () => {
  const { id } = toDelete.value
  await store.deleteChat(id)
  return id
}
</script>
