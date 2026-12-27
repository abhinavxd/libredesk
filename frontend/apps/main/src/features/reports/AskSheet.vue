<template>
  <Sheet v-model:open="open">
    <SheetContent class="flex w-full flex-col gap-0 p-0 sm:max-w-2xl">
      <SheetHeader class="flex-row items-center gap-2 space-y-0 border-b border-border py-3 pl-5 pr-14 text-left">
        <div class="min-w-0 flex-1">
          <SheetTitle>{{ $t('globals.messages.askJuno') }}</SheetTitle>
          <SheetDescription class="truncate">{{ $t('report.ask.about', { page }) }}</SheetDescription>
        </div>
        <Button v-if="store.currentID" type="button" variant="outline" size="sm" @click="store.currentID = 0">
          <SquarePen aria-hidden="true" />
          {{ $t('globals.messages.newChat') }}
        </Button>
        <Button
          :as="RouterLink"
          :to="{ name: 'reports-ask', params: { id: store.currentID || undefined } }"
          variant="ghost"
          size="icon"
          class="size-8"
          :title="$t('globals.messages.openFullPage')"
          :aria-label="$t('globals.messages.openFullPage')"
        >
          <Maximize2 aria-hidden="true" />
        </Button>
      </SheetHeader>
      <AskChat v-model:chat-id="store.currentID" class="min-h-0 flex-1" :page="page" :filters="filters" />
    </SheetContent>
  </Sheet>
</template>

<script setup>
import { RouterLink } from 'vue-router'
import { Maximize2, SquarePen } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@shared-ui/components/ui/sheet'
import { useReportChatStore } from '@main/stores/reportChats'
import AskChat from './AskChat.vue'

defineProps({
  page: { type: String, required: true },
  filters: { type: Object, required: true }
})
const open = defineModel('open', { type: Boolean, default: false })
const store = useReportChatStore()
</script>
