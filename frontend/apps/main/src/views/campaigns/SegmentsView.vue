<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] space-y-4">
      <div class="flex items-center justify-between gap-2">
        <p class="text-sm text-muted-foreground">{{ $t('campaign.segment.intro') }}</p>
        <Button as-child>
          <router-link :to="{ name: 'campaign-segment-new' }">{{ $t('campaign.segment.new') }}</router-link>
        </Button>
      </div>
      <div class="rounded-md border" :class="{ 'opacity-50': loading }">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{{ $t('globals.terms.name') }}</TableHead>
              <TableHead class="hidden sm:table-cell">{{ $t('globals.terms.description') }}</TableHead>
              <TableHead class="text-right">{{ $t('globals.terms.contact', 2) }}</TableHead>
              <TableHead class="w-px" />
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="s in segments" :key="s.id" :data-segment-id="s.id">
              <TableCell class="font-medium">
                <router-link :to="{ name: 'campaign-segment-edit', params: { id: s.id } }" class="hover:underline">
                  {{ s.name }}
                </router-link>
              </TableCell>
              <TableCell class="hidden sm:table-cell text-muted-foreground">{{ s.description || '–' }}</TableCell>
              <TableCell class="text-right tabular-nums" data-testid="segment-count">
                {{ s.contacts >= 0 ? s.contacts : '–' }}
              </TableCell>
              <TableCell class="text-right whitespace-nowrap space-x-1">
                <Button variant="ghost" size="sm" as="a" :href="`/api/v1/contact-segments/${s.id}/export`">
                  <Download class="h-4 w-4" />
                  <span class="sr-only">CSV</span>
                </Button>
                <Button variant="ghost" size="sm" @click="toDelete = s">
                  <Trash2 class="h-4 w-4" />
                  <span class="sr-only">{{ $t('globals.messages.delete') }}</span>
                </Button>
              </TableCell>
            </TableRow>
            <TableEmpty v-if="!loading && !segments.length" :colspan="4">
              {{ $t('campaign.segment.empty') }}
            </TableEmpty>
          </TableBody>
        </Table>
      </div>
    </div>

    <AlertDialog :open="!!toDelete" @update:open="(v) => !v && (toDelete = null)">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{{ $t('campaign.segment.deleteTitle') }}</AlertDialogTitle>
          <AlertDialogDescription>{{ $t('campaign.segment.deleteConfirm', { name: toDelete?.name }) }}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" @click="remove">{{ $t('globals.messages.delete') }}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { Download, Trash2 } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle
} from '@shared-ui/components/ui/alert-dialog'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import api from '@main/api'

const emitter = useEmitter()
const segments = ref([])
const loading = ref(false)
const toDelete = ref(null)

const load = async () => {
  loading.value = true
  try {
    const { data } = await api.getSegments()
    segments.value = data.data || []
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    loading.value = false
  }
}

const remove = async () => {
  const s = toDelete.value
  toDelete.value = null
  try {
    await api.deleteSegment(s.id)
    await load()
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  }
}

onMounted(load)
</script>
