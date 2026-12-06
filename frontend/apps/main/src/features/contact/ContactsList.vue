<template>
  <div class="min-h-full flex flex-col">
    <!-- Main Content Area -->
    <div class="flex flex-wrap gap-4 pb-4">
      <div class="flex flex-wrap items-center gap-3 mb-4 w-full">
        <!-- Search Input -->
        <SearchInput
          class="min-w-0 basis-full sm:basis-auto flex-1 sm:max-w-sm"
          v-model="searchTerm"
          :placeholder="$t('globals.messages.searchByNameEmailOrPhone')"
          :clear-label="$t('globals.messages.clearSearch')"
          @update:model-value="fetchContactsDebounced"
        />

        <!-- Order By Popover -->
        <Popover>
          <PopoverTrigger as-child>
            <Button
              type="button"
              variant="outline"
              size="icon"
              class="size-9"
              :aria-label="$t('globals.messages.sortBy')"
            >
              <ArrowDownWideNarrow size="18" class="text-muted-foreground cursor-pointer" />
            </Button>
          </PopoverTrigger>
          <PopoverContent class="w-[200px] p-4 flex flex-col gap-4">
            <!-- order by field -->
            <Select v-model="orderByField" @update:model-value="fetchContacts">
              <SelectTrigger class="h-8 w-full">
                <SelectValue :placeholder="orderByField" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem :value="'users.created_at'">{{
                  $t('globals.terms.createdAt')
                }}</SelectItem>
                <SelectItem :value="'users.email'">{{ $t('globals.terms.email') }}</SelectItem>
              </SelectContent>
            </Select>

            <!-- order by direction -->
            <Select v-model="orderByDirection" @update:model-value="fetchContacts">
              <SelectTrigger class="h-8 w-full">
                <SelectValue :placeholder="orderByDirection" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem :value="'asc'">{{ $t('globals.terms.ascending') }}</SelectItem>
                <SelectItem :value="'desc'">{{ $t('globals.terms.descending') }}</SelectItem>
              </SelectContent>
            </Select>
          </PopoverContent>
        </Popover>

        <Importer
          v-if="userStore.can('contacts:import')"
          class="ml-auto"
          entity-key="globals.terms.contact"
          :upload-fn="api.importContacts"
          :get-status-fn="api.getContactImportStatus"
          :form-fields="{ default_country: importCountry }"
          @import-complete="fetchContacts"
        >
          <template #options>
            <div class="space-y-1">
              <label class="text-sm font-medium">{{ $t('contact.import.defaultCountry') }}</label>
              <ComboBox
                v-model="importCountry"
                :items="countryOptions"
                :placeholder="$t('globals.terms.select')"
                button-class="bg-transparent w-full"
              >
                <template #item="{ item }">
                  <span class="mr-2">{{ item.emoji }}</span>{{ item.label }}
                </template>
                <template #selected="{ selected }">
                  <span v-if="selected">{{ selected.emoji }} {{ selected.label }}</span>
                </template>
              </ComboBox>
              <p class="text-xs text-muted-foreground">{{ $t('contact.import.defaultCountryHint') }}</p>
            </div>
          </template>
          <template #csv-example>
            <div class="bg-muted p-3 rounded-md text-xs font-mono overflow-x-auto leading-relaxed">
              <div>first_name,last_name,email,phone,tags,marketing_consent,attr.plan</div>
              <div>Ana,Ruiz,ana@example.com,+34600112233,vip;madrid,yes,pro</div>
              <div>Luis,Gil,,612345678,nuevo,,basic</div>
            </div>
            <p class="text-xs mt-2 text-muted-foreground">{{ $t('contact.import.formatHint') }}</p>
          </template>
        </Importer>
        <Button
          v-if="userStore.can('contacts:write')"
          type="button"
          size="sm"
          class="flex items-center h-8"
          :class="{ 'ml-auto': !userStore.can('contacts:import') }"
          @click="showCreateDialog = true"
        >
          {{ $t('contact.new') }}
        </Button>
      </div>

      <!-- Loading State -->
      <div v-if="loading" class="flex flex-col gap-4 w-full">
        <Card v-for="i in perPage" :key="i" class="p-4 flex-shrink-0">
          <div class="flex items-center gap-4">
            <Skeleton class="h-10 w-10 rounded-full" />
            <div class="space-y-2">
              <Skeleton class="h-3 w-[160px]" />
              <Skeleton class="h-3 w-[140px]" />
            </div>
          </div>
        </Card>
      </div>

      <!-- Loaded State -->
      <template v-else>
        <router-link
          v-for="contact in contacts"
          :key="contact.id"
          :to="{ name: 'contact-detail', params: { id: contact.id } }"
          class="block w-full rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Card class="p-4 w-full transition-colors duration-150 hover:bg-accent/50">
            <div class="flex items-center gap-4">
              <Avatar class="h-10 w-10 border">
                <AvatarImage :src="contact.avatar_url || ''" />
                <AvatarFallback class="text-sm font-medium">
                  {{ getInitials(contact.first_name, contact.last_name) }}
                </AvatarFallback>
              </Avatar>

              <div class="space-y-1 overflow-hidden flex-1">
                <div class="flex items-center gap-2">
                  <h4 class="ui-subheading truncate">
                    {{ contact.first_name }} {{ contact.last_name }}
                  </h4>
                  <Badge v-if="contact.type" variant="secondary" class="text-xs px-1.5 py-0">
                    {{
                      contact.type === 'visitor'
                        ? $t('contact.type.visitor')
                        : $t('contact.type.contact')
                    }}
                  </Badge>
                </div>
                <p class="text-xs text-muted-foreground truncate">
                  {{ contact.email }}
                </p>
                <div
                  v-if="contact.external_user_id"
                  class="flex items-center gap-1 text-xs text-muted-foreground"
                >
                  <IdCardIcon size="12" class="flex-shrink-0" />
                  <span class="truncate">{{ contact.external_user_id }}</span>
                </div>
              </div>
            </div>
          </Card>
        </router-link>
        <div v-if="contacts.length === 0" class="flex items-center justify-center w-full h-32">
          <p class="text-lg text-muted-foreground">{{ $t('contact.noContactsFound') }}</p>
        </div>
      </template>
    </div>

    <PaginationBar v-model:page="page" v-model:per-page="perPage" :total-pages="totalPages" />
  </div>

  <CreateContactDialog v-model:open="showCreateDialog" @created="onContactCreated" />
</template>

<script setup>
import { ref, onMounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Card } from '@shared-ui/components/ui/card'
import { Skeleton } from '@shared-ui/components/ui/skeleton'
import { Avatar, AvatarImage, AvatarFallback } from '@shared-ui/components/ui/avatar'
import { Badge } from '@shared-ui/components/ui/badge'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@shared-ui/components/ui/select'
import SearchInput from '@shared-ui/components/SearchInput.vue'
import { Button } from '@shared-ui/components/ui/button'
import { ArrowDownWideNarrow, IdCardIcon } from 'lucide-vue-next'
import { Popover, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { useDebounceFn } from '@vueuse/core'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { useEmitter } from '@main/composables/useEmitter'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import PaginationBar from '@main/components/pagination/PaginationBar.vue'
import CreateContactDialog from './CreateContactDialog.vue'
import Importer from '@main/components/importer/Importer.vue'
import ComboBox from '@shared-ui/components/ui/combobox/ComboBox.vue'
import { countryOptions } from '@shared-ui/constants/countries.js'
import { useUserStore } from '@main/stores/user'
import api from '@main/api'

const contacts = ref([])
const loading = ref(false)
const page = ref(1)
const perPage = ref(15)
const totalPages = ref(0)
const searchTerm = ref('')
const orderByField = ref('users.created_at')
const orderByDirection = ref('desc')
const total = ref(0)
const showCreateDialog = ref(false)
const importCountry = ref('')
const emitter = useEmitter()
const router = useRouter()
const userStore = useUserStore()
let fetchRequestId = 0

const fetchContactsDebounced = useDebounceFn(() => {
  if (page.value === 1) {
    fetchContacts()
  } else {
    page.value = 1
  }
}, 300)

const fetchContacts = async () => {
  const requestId = ++fetchRequestId
  loading.value = true
  let filterJSON = ''
  if (searchTerm.value && searchTerm.value.length >= 3) {
    filterJSON = JSON.stringify({
      logic: 'OR',
      rules: ['email', 'phone_number', 'full_name'].map((field) => ({
        model: 'users',
        field,
        operator: 'ilike',
        value: searchTerm.value
      }))
    })
  }
  try {
    const response = await api.getContacts({
      page: page.value,
      page_size: perPage.value,
      filters: filterJSON,
      order: orderByDirection.value,
      order_by: orderByField.value
    })
    if (requestId !== fetchRequestId) return
    contacts.value = response.data.data.results
    totalPages.value = response.data.data.total_pages
    total.value = response.data.data.total
  } catch (error) {
    if (requestId !== fetchRequestId) return
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    if (requestId === fetchRequestId) loading.value = false
  }
}

const getInitials = (firstName, lastName) => {
  return `${firstName?.[0] || ''}${lastName?.[0] || ''}`.toUpperCase()
}

const onContactCreated = (contact) => {
  router.push({ name: 'contact-detail', params: { id: contact.id } })
}

watch([page, perPage], fetchContacts)

onMounted(() => {
  fetchContacts()
})
</script>
