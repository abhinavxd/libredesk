<template>
  <AdminSplitLayout :fixed-help="!!livechatPreview">
    <template #content>
      <router-view />
    </template>

    <template #help>
      <!-- The livechat form writes its live config here so the preview replaces the help rail. -->
      <div v-if="livechatPreview" class="space-y-4 sticky top-2">
        <div class="space-y-2">
          <div class="flex items-center justify-end gap-2">
            <div class="flex items-center gap-2">
              <Tabs v-model="previewUserType">
                <TabsList class="w-max justify-start h-8 p-0.5">
                  <TabsTrigger value="visitors" class="text-xs">
                    {{ $t('admin.inbox.livechat.userSettings.visitors') }}
                  </TabsTrigger>
                  <TabsTrigger value="users" class="text-xs">
                    {{ $t('globals.terms.users') }}
                  </TabsTrigger>
                </TabsList>
              </Tabs>
              <PreviewThemeToggle v-model="previewTheme" />
            </div>
          </div>
          <LivechatWidgetPreview :config="livechatPreview" :user-type="previewUserType" />
        </div>
        <div class="space-y-1">
          <p class="ui-description">{{ $t('admin.inbox.help.livechat') }}</p>
          <a
            href="https://docs.libredesk.io/configuration/livechat"
            target="_blank"
            rel="noopener noreferrer"
            class="link-style text-sm"
          >
            {{ $t('globals.terms.learnMore') }}
          </a>
        </div>
      </div>
      <div v-else class="space-y-4">
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('globals.terms.email') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.email') }}</p>
          <a
            href="https://docs.libredesk.io/configuration/connecting-inboxes"
            target="_blank"
            rel="noopener noreferrer"
            class="link-style text-sm"
          >
            {{ $t('globals.terms.learnMore') }}
          </a>
        </div>
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('globals.terms.liveChat') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.livechat') }}</p>
          <a
            href="https://docs.libredesk.io/configuration/livechat"
            target="_blank"
            rel="noopener noreferrer"
            class="link-style text-sm"
          >
            {{ $t('globals.terms.learnMore') }}
          </a>
        </div>
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('globals.terms.whatsapp') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.whatsapp') }}</p>
          <a
            href="https://docs.libredesk.io/configuration/whatsapp"
            target="_blank"
            rel="noopener noreferrer"
            class="link-style text-sm"
          >
            {{ $t('globals.terms.learnMore') }}
          </a>
        </div>
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('globals.terms.telegram') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.telegram') }}</p>
          <a
            href="https://core.telegram.org/bots/tutorial"
            target="_blank"
            rel="noopener noreferrer"
            class="link-style text-sm"
          >
            {{ $t('globals.terms.learnMore') }}
          </a>
        </div>
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('admin.inbox.api.title') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.api') }}</p>
        </div>
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('admin.inbox.messenger.title') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.messenger') }}</p>
        </div>
        <div class="space-y-1">
          <p class="text-sm font-medium text-foreground">{{ $t('admin.inbox.instagram.title') }}</p>
          <p class="ui-description">{{ $t('admin.inbox.help.instagram') }}</p>
        </div>
      </div>
    </template>
  </AdminSplitLayout>
</template>

<script setup>
import { ref, provide } from 'vue'
import AdminSplitLayout from '@/layouts/admin/AdminSplitLayout.vue'
import LivechatWidgetPreview from '@/features/admin/inbox/LivechatWidgetPreview.vue'
import { Tabs, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import PreviewThemeToggle from '@/components/PreviewThemeToggle.vue'

const previewUserType = ref('visitors')
const previewTheme = ref('light')
const livechatPreview = ref(null)
provide('livechatPreview', livechatPreview)
provide('livechatPreviewTheme', previewTheme)
</script>
