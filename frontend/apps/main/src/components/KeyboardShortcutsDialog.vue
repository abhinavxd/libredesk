<template>
  <Dialog :open="open" @update:open="$emit('update:open', $event)">
    <DialogContent class="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
      <DialogHeader>
        <DialogTitle>{{ t('navigation.keyboardShortcuts') }}</DialogTitle>
        <DialogDescription v-if="isMac">{{ t('shortcuts.optionHint') }}</DialogDescription>
      </DialogHeader>
      <div class="mt-2 space-y-6">
        <div v-for="group in groups" :key="group.title" class="space-y-3">
          <h4 class="sidebar-section-label">
            {{ group.title }}
          </h4>
          <div class="space-y-2">
            <div
              v-for="item in group.items"
              :key="item.label"
              class="flex items-center justify-between text-sm"
            >
              <span>{{ item.label }}</span>
              <span class="flex items-center gap-1">
                <kbd
                  v-for="key in item.keys"
                  :key="key"
                  class="inline-flex h-5 min-w-5 items-center justify-center rounded-md border bg-muted px-1.5 font-mono text-[10px] font-medium text-muted-foreground"
                >
                  {{ key }}
                </kbd>
              </span>
            </div>
          </div>
        </div>
      </div>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { isMac } from '@shared-ui/utils/keyboard'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@shared-ui/components/ui/dialog'

defineProps({
  open: {
    type: Boolean,
    default: false
  }
})
defineEmits(['update:open'])

const { t } = useI18n()

const mod = isMac ? '⌘' : 'Ctrl'
const alt = isMac ? '⌥' : 'Alt'

const groups = computed(() => [
  {
    title: t('globals.terms.general'),
    items: [
      { label: t('shortcuts.openCommandBar'), keys: [mod, 'K'] },
      { label: t('navigation.keyboardShortcuts'), keys: [mod, '/'] },
      { label: t('conversation.newConversation'), keys: [alt, 'C'] }
    ]
  },
  {
    title: t('globals.terms.conversation', 2),
    items: [
      { label: t('shortcuts.previousConversation'), keys: [alt, 'J'] },
      { label: t('shortcuts.nextConversation'), keys: [alt, 'K'] },
      { label: t('shortcuts.toggleListLayout'), keys: [alt, 'L'] },
      { label: t('globals.terms.snooze'), keys: [alt, 'Z'] },
      { label: t('actions.setPriority'), keys: [alt, 'P'] },
      { label: t('actions.assignAgent'), keys: [alt, 'A'] },
      { label: t('command.switchToReply'), keys: [alt, 'R'] },
      { label: t('command.switchToPrivateNote'), keys: [alt, 'N'] },
      { label: t('conversation.bulkActions.selectConversation'), keys: [alt, 'X'] },
      { label: t('globals.terms.resolve'), keys: [alt, 'E'] },
      { label: t('globals.terms.reopen'), keys: [alt, 'O'] }
    ]
  },
  {
    title: t('shortcuts.replyEditor'),
    items: [
      { label: t('actions.openMacros'), keys: [mod, 'M'] },
      { label: t('shortcuts.toggleReplyType'), keys: [mod, 'P'] },
      { label: t('shortcuts.minimizeReplyBox'), keys: [alt, 'M'] },
      { label: t('actions.sendReply'), keys: ['Ctrl', 'Enter'] },
      { label: t('globals.terms.bold'), keys: [mod, 'B'] },
      { label: t('globals.terms.italic'), keys: [mod, 'I'] }
    ]
  }
])
</script>
