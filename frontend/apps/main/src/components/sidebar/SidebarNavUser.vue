<template>
  <DropdownMenu>
    <DropdownMenuTrigger as-child>
      <SidebarMenuButton size="default" class="p-0">
        <div class="relative flex shrink-0">
          <Avatar class="h-8 w-8">
            <AvatarImage :src="userStore.avatar" alt="U" />
            <AvatarFallback>
              {{ userStore.getInitials }}
            </AvatarFallback>
          </Avatar>
          <StatusDot
            :status="userStore.user.availability_status"
            size="sm"
            class="absolute bottom-0 right-0"
          />
        </div>
        <div class="grid flex-1 text-left text-sm leading-tight">
          <span class="truncate font-semibold">{{ userStore.getFullName }}</span>
          <span class="truncate text-xs">{{ userStore.email }}</span>
        </div>
        <ChevronsUpDown class="ml-auto size-4" />
      </SidebarMenuButton>
    </DropdownMenuTrigger>
    <DropdownMenuContent
      class="min-w-56"
      :side="isMobile ? 'bottom' : 'right'"
      :align="isMobile ? 'start' : 'end'"
      :side-offset="8"
      :align-offset="isMobile ? 0 : 40"
    >
      <DropdownMenuLabel class="font-normal space-y-2 px-2">
        <!-- User header -->
        <div class="flex items-center gap-2 py-1.5 text-left text-sm">
          <Avatar class="h-8 w-8">
            <AvatarImage :src="userStore.avatar" alt="U" />
            <AvatarFallback>
              {{ userStore.getInitials }}
            </AvatarFallback>
          </Avatar>
          <div class="flex-1 flex flex-col leading-tight">
            <span class="truncate font-semibold">{{ userStore.getFullName }}</span>
            <span class="truncate text-xs text-muted-foreground">{{ userStore.email }}</span>
          </div>
        </div>

        <div class="space-y-2">
          <div class="flex items-center justify-between text-sm">
            <span class="text-muted-foreground">{{ t('globals.terms.theme') }}</span>
            <Tabs :model-value="themePreference" activation-mode="manual">
              <TabsList class="h-7 p-0.5">
                <Tooltip v-for="option in THEME_OPTIONS" :key="option.value">
                  <TooltipTrigger as-child>
                    <TabsTrigger
                      :value="option.value"
                      class="px-2 py-1"
                      :aria-label="t(option.label)"
                      @click="setTheme(option.value, $event)"
                    >
                      <component :is="option.icon" class="size-3.5" />
                    </TabsTrigger>
                  </TooltipTrigger>
                  <TooltipContent>{{ t(option.label) }}</TooltipContent>
                </Tooltip>
              </TabsList>
            </Tabs>
          </div>

          <div class="border-t border-border pt-3 space-y-3">
            <!-- Away toggle -->
            <div class="flex items-center justify-between text-sm">
              <span class="text-muted-foreground">{{ t('navigation.away') }}</span>
              <Switch
                :checked="
                  ['away_manual', 'away_and_reassigning'].includes(
                    userStore.user.availability_status
                  )
                "
                @update:checked="
                  (val) => userStore.updateUserAvailability(val ? 'away_manual' : 'online')
                "
              />
            </div>
            <!-- Reassign toggle -->
            <div class="flex items-center justify-between text-sm">
              <span class="text-muted-foreground">{{ t('navigation.reassignReplies') }}</span>
              <Switch
                :checked="userStore.user.availability_status === 'away_and_reassigning'"
                @update:checked="
                  (val) =>
                    userStore.updateUserAvailability(val ? 'away_and_reassigning' : 'away_manual')
                "
              />
            </div>
          </div>
        </div>
      </DropdownMenuLabel>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        <DropdownMenuItem @click.prevent="router.push({ name: 'account' })">
          <CircleUserRound size="18" class="mr-2" />
          {{ t('globals.terms.account') }}
        </DropdownMenuItem>
      </DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        <DropdownMenuItem @click="shortcutsDialog.show">
          <Keyboard size="18" class="mr-2" />
          {{ t('navigation.keyboardShortcuts') }}
        </DropdownMenuItem>
      </DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuItem @click="logout">
        <LogOut size="18" class="mr-2" />
        {{ t('navigation.logout') }}
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger
} from '@shared-ui/components/ui/dropdown-menu'
import { SidebarMenuButton } from '@shared-ui/components/ui/sidebar'
import { Avatar, AvatarFallback, AvatarImage } from '@shared-ui/components/ui/avatar'
import StatusDot from '@shared-ui/components/StatusDot.vue'
import { Switch } from '@shared-ui/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import {
  ChevronsUpDown,
  CircleUserRound,
  Keyboard,
  LogOut,
  Monitor,
  Moon,
  Sun
} from 'lucide-vue-next'
import { useUserStore } from '@main/stores/user'
import { useIsMobile } from '@shared-ui/composables'
import { useRouter } from 'vue-router'
import { useKeyboardShortcutsDialog } from '@main/composables/useKeyboardShortcutsDialog'
import { useLogout } from '@main/composables/useLogout'
import { revealTheme } from '@main/utils/theme-reveal'

import { useColorMode } from '@vueuse/core'

// 'auto' follows the OS color scheme.
const THEME_OPTIONS = [
  { value: 'auto', label: 'globals.terms.system', icon: Monitor },
  { value: 'light', label: 'globals.terms.light', icon: Sun },
  { value: 'dark', label: 'globals.terms.dark', icon: Moon }
]

const isMobile = useIsMobile()
const { store: themePreference, system, state: shownTheme } = useColorMode()
const userStore = useUserStore()
const router = useRouter()
const { t } = useI18n()
const shortcutsDialog = useKeyboardShortcutsDialog()
const logout = useLogout()

const setTheme = (theme, event) => {
  const applyTheme = () => {
    themePreference.value = theme
  }
  const looksDifferent = (theme === 'auto' ? system.value : theme) !== shownTheme.value
  // Enter and Space send a click without a position, so those switch at once.
  if (event.detail > 0 && looksDifferent) revealTheme(event, applyTheme)
  else applyTheme()
}
</script>
