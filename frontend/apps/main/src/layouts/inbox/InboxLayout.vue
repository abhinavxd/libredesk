<template>
  <ResizablePanelGroup
    v-if="!isSearchRoute"
    ref="panelGroupRef"
    direction="horizontal"
    class="h-full min-h-0 w-full"
    @layout="onLayoutChange"
  >
    <!-- Conversation List Panel -->
    <ResizablePanel
      v-if="!isMobile"
      v-show="showsList"
      ref="listPanelRef"
      :order="1"
      :default-size="listSize"
      :min-size="listMinSize"
      :max-size="isTable ? 75 : 45"
      class="min-w-0 overflow-hidden rounded-xl border border-border bg-background"
    >
      <ConversationList />
    </ResizablePanel>

    <ResizableHandle
      v-if="!isMobile"
      v-show="showsList && showsDetail"
      class="w-1 bg-transparent after:w-1 can-hover:hover:after:bg-border"
      :aria-label="$t('globals.terms.conversation', 2)"
    />

    <!-- v-show, not v-if: the list keeps its scroll position. -->
    <ConversationList
      v-if="isMobile"
      v-show="isListRoute"
      class="h-full w-full overflow-hidden rounded-xl border border-border bg-background"
    />

    <!-- Conversation Detail Panel -->
    <ResizablePanel
      v-show="showsDetail"
      :order="2"
      :min-size="isMobile ? 100 : 25"
      class="min-w-0"
    >
      <router-view v-slot="{ Component }">
        <keep-alive>
          <component :is="Component" />
        </keep-alive>
      </router-view>
    </ResizablePanel>
  </ResizablePanelGroup>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useElementSize, useStorage } from '@vueuse/core'
import ConversationList from '@/features/conversation/list/ConversationList.vue'
import { useConversationListDisplay } from '@/features/conversation/list/useConversationListDisplay'
import { useIsMobile } from '@shared-ui/composables'
import {
  ResizablePanelGroup,
  ResizablePanel,
  ResizableHandle
} from '@shared-ui/components/ui/resizable'

defineOptions({ name: 'InboxLayout' })

const route = useRoute()
const isMobile = useIsMobile()
const isSearchRoute = computed(() => route.name === 'search')
const { isTable, opensFullWidth } = useConversationListDisplay()
const panelGroupRef = ref(null)
const listPanelRef = ref(null)
const { width: panelGroupWidth } = useElementSize(panelGroupRef)
const listMinSize = computed(() =>
  panelGroupWidth.value > 0 ? Math.min(45, (240 / panelGroupWidth.value) * 100) : 20
)

// Every detail route is its list route's name plus `-conversation`.
const isListRoute = computed(() => !String(route.name).endsWith('-conversation'))

// The detail panel stays mounted while hidden, because the inbox view inside it loads the list.
const showsDetail = computed(() => {
  if (isMobile.value || isTable.value) return !isListRoute.value
  return true
})
const showsList = computed(() => isListRoute.value || !opensFullWidth.value)

// [conversationList, conversationDetail]
const panelSizes = useStorage('inboxPanelSizes', [25, 75])
const tablePanelSizes = useStorage('inboxTableSizes', [50, 50])
const listSize = computed(() => (isTable.value ? tablePanelSizes.value[0] : panelSizes.value[0]))

let isSwitchingLayout = false
const onLayoutChange = (sizes) => {
  if (sizes.length !== 2 || isSwitchingLayout) return
  if (isTable.value) tablePanelSizes.value = sizes
  else panelSizes.value = sizes
}

// The new size limits resize the panel on their own first, and saving that would replace the agent's width.
watch(isTable, () => {
  isSwitchingLayout = true
  requestAnimationFrame(() => {
    isSwitchingLayout = false
    listPanelRef.value?.resize(listSize.value)
  })
})
</script>
