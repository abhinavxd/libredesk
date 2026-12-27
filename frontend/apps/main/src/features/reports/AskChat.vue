<template>
  <div class="flex h-full min-h-0 flex-col">
    <DrilldownProvider>
      <div ref="scroller" class="min-h-0 flex-1 overflow-y-auto">
        <div class="mx-auto flex min-h-full w-full max-w-3xl flex-col gap-6 p-4 md:p-6">
          <div v-if="loading" class="flex flex-1 items-center justify-center text-muted-foreground">
            <DotLoader />
            <span class="sr-only">{{ $t('globals.terms.loading') }}</span>
          </div>

          <div v-else-if="!messages.length" class="flex flex-1 flex-col items-center justify-center gap-5 text-center">
            <JunoIcon class="size-10 text-primary" />
            <div class="space-y-1">
              <h2 class="ui-heading">{{ $t('report.ask.title') }}</h2>
              <p class="ui-description">{{ $t('report.ask.description') }}</p>
            </div>
            <div class="grid w-full gap-2 sm:max-w-xl">
              <Button
                v-for="suggestion in suggestions"
                :key="suggestion"
                type="button"
                variant="outline"
                class="h-auto min-h-9 w-full justify-start whitespace-normal text-left font-normal"
                :disabled="sending"
                @click="send(suggestion)"
              >
                {{ suggestion }}
              </Button>
            </div>
          </div>

          <template v-for="message in messages" v-else :key="message.id">
            <div v-if="message.role === 'user'" ref="questions" class="flex justify-end">
              <p class="max-w-[85%] whitespace-pre-wrap rounded-lg bg-primary px-3 py-2 text-sm text-primary-foreground [overflow-wrap:anywhere]">{{ message.content }}</p>
            </div>
            <article v-else class="space-y-4 duration-200 ease-out animate-in fade-in-0">
              <Letter
                :html="message.content"
                :rewrite-external-links="conversationLink"
                :rewrite-external-resources="() => ''"
                class="native-html overflow-x-auto text-sm [overflow-wrap:break-word] [&_table]:my-3 [&_table]:w-full [&_td]:border-b [&_td]:border-border [&_td]:px-3 [&_td]:py-2 [&_td]:align-top [&_td]:tabular-nums [&_th]:border-b [&_th]:border-border [&_th]:px-3 [&_th]:py-2 [&_th]:text-left [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted-foreground"
              />
              <ReportWidget v-for="(card, i) in message.cards" :key="i" :card="card" standalone>
                <template #actions>
                  <Button type="button" variant="outline" size="sm" @click="cardToAdd = card">
                    <BookmarkPlus aria-hidden="true" />
                    {{ $t('report.addToReport') }}
                  </Button>
                </template>
              </ReportWidget>
              <div class="flex items-start gap-1">
                <AskSources v-if="message.sources.length" :sources="message.sources" />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  class="ml-auto size-8 shrink-0 text-muted-foreground"
                  :title="$t('globals.terms.copy')"
                  :aria-label="$t('globals.terms.copy')"
                  @click="copy(message.content)"
                >
                  <Copy aria-hidden="true" />
                </Button>
              </div>
            </article>
          </template>

          <!-- The height leaves room for the steps, so the question does not move while they arrive. -->
          <div v-if="chat?.running" class="min-h-[50vh] space-y-2" role="status">
            <TransitionGroup
              v-if="chat.steps?.length"
              tag="ul"
              class="space-y-1 text-sm text-muted-foreground"
              enter-active-class="transition duration-200 ease-out"
              enter-from-class="opacity-0 motion-safe:translate-y-1"
            >
              <li v-for="(step, i) in chat.steps" :key="i" class="flex items-start gap-2">
                <Check class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                <span>{{ sourceText(step) }}</span>
              </li>
            </TransitionGroup>
            <p class="flex items-center gap-2 text-sm text-muted-foreground">
              <DotLoader aria-hidden="true" />
              {{ $t('report.ask.working') }}
            </p>
          </div>
          <div v-else-if="failure" ref="alert" class="flex flex-wrap items-center gap-3 rounded-lg border border-border p-3" role="alert">
            <p class="min-w-0 flex-1 text-sm">{{ failure }}</p>
            <Button type="button" variant="outline" size="sm" :disabled="sending" @click="retry">{{ $t('globals.terms.tryAgain') }}</Button>
          </div>
        </div>
      </div>

      <form class="mx-auto w-full max-w-3xl shrink-0 p-4 pt-0 md:px-6" @submit.prevent="send(input)">
        <div class="flex items-end gap-2 rounded-lg border border-input bg-background p-1.5 shadow-sm focus-within:ring-1 focus-within:ring-ring">
          <Textarea
            v-model="input"
            rows="1"
            maxlength="4000"
            class="max-h-40 min-h-9 flex-1 resize-none [field-sizing:content] border-0 bg-transparent py-2 shadow-none focus-visible:ring-0"
            :placeholder="$t('report.ask.placeholder')"
            :aria-label="$t('report.ask.placeholder')"
            @keydown.enter.exact="sendOnEnter"
          />
          <Button type="submit" size="icon" :disabled="!input.trim() || sending || chat?.running" :aria-label="$t('globals.messages.send')">
            <ArrowUp aria-hidden="true" />
          </Button>
        </div>
        <p class="mt-2 text-center text-xs text-muted-foreground">{{ $t('report.ask.note') }}</p>
      </form>
    </DrilldownProvider>
    <AddToReportDialog :card="cardToAdd" @close="cardToAdd = null" />
  </div>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowUp, BookmarkPlus, Check, Copy } from 'lucide-vue-next'
import { Letter } from 'vue-letter'
import { Button } from '@shared-ui/components/ui/button'
import { DotLoader } from '@shared-ui/components/ui/loader'
import { Textarea } from '@shared-ui/components/ui/textarea'
import { getTextFromHTML } from '@shared-ui/utils/string.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import JunoIcon from '@main/features/conversation/sidebar/JunoIcon.vue'
import AddToReportDialog from './AddToReportDialog.vue'
import AskSources from './AskSources.vue'
import DrilldownProvider from './DrilldownProvider.vue'
import ReportWidget from './ReportWidget.vue'
import { useSourceText } from './ask'
import { useReportChat } from './useReportChat'

const props = defineProps({
  // The report the questions are about, with its filters. Empty on the Ask Juno page.
  page: { type: String, default: '' },
  filters: { type: Object, default: () => ({}) }
})
const chatID = defineModel('chatId', { type: Number, default: 0 })

const { t } = useI18n()
const emitter = useEmitter()
const sourceText = useSourceText(t)
const { chat, loading, sending, error, load, ask } = useReportChat(chatID)

const input = ref('')
const scroller = ref(null)
const questions = ref([])
const alert = ref(null)
const cardToAdd = ref(null)

const messages = computed(() => chat.value?.messages ?? [])
const suggestions = computed(() => [
  ...(props.page ? [t('report.ask.suggestion.explain')] : []),
  t('report.ask.suggestion.changes'),
  t('report.ask.suggestion.slow'),
  t('report.ask.suggestion.topics'),
  t('report.ask.suggestion.ratings')
])
// A question without an answer can follow a restart of the server, which leaves no error behind.
const failure = computed(() => {
  if (error.value || !messages.value.length) return error.value
  if (chat.value.error) return chat.value.error
  return messages.value.at(-1).role === 'user' ? t('report.ask.unanswered') : ''
})

// Conversations are untrusted text that could talk the AI into adding a link or an image, so only links to conversations stay.
const conversationLink = (href) => (/^\/inboxes\/assigned\/conversation\/[\w-]+$/.test(href) ? href : '')

const send = async (question) => {
  const text = question.trim()
  if (!text || sending.value || chat.value?.running) return
  const id = chatID.value
  input.value = ''
  const isSent = await ask(text, { page: props.page, filters: props.filters })
  if (!isSent && chatID.value === id && !input.value) input.value = text
}
const sendOnEnter = (event) => {
  // Enter also confirms a word in languages that are typed with an input method.
  if (event.isComposing) return
  event.preventDefault()
  send(input.value)
}

const retry = () => {
  const last = messages.value.at(-1)
  if (last?.role === 'user') send(last.content)
  else if (chatID.value) load()
  else error.value = ''
}

const copy = async (html) => {
  try {
    await navigator.clipboard.writeText(getTextFromHTML(html))
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('globals.messages.copied') })
  } catch {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: t('copilot.copyFailed') })
  }
}

watch(
  () => messages.value.length,
  async () => {
    await nextTick()
    const question = questions.value?.at(-1)
    if (!question) return
    // Starts 16px above the last question, so a long answer is read from its beginning.
    // Only the chat scrolls, because scrollIntoView would also move the page around it.
    scroller.value.scrollTop += question.getBoundingClientRect().top - scroller.value.getBoundingClientRect().top - 16
  }
)
// A long answer above it can push the error out of sight.
watch(failure, async (message) => {
  if (!message) return
  await nextTick()
  alert.value?.scrollIntoView({ block: 'nearest' })
})
</script>
