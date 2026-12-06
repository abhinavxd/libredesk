<template>
  <!-- On a phone each condition is a box with full-width fields, so conditions do not run together. -->
  <div class="flex flex-wrap items-center gap-2 max-sm:rounded-md max-sm:border max-sm:p-3" data-testid="segment-condition">
    <Select :model-value="modelValue.field" @update:model-value="(f) => emit('update:modelValue', changeField(modelValue, f))">
      <SelectTrigger class="h-9 w-full sm:w-48" data-testid="condition-field">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem v-for="f in Object.keys(FIELDS)" :key="f" :value="f">
          {{ $t(`campaign.segment.field.${f}`) }}
        </SelectItem>
      </SelectContent>
    </Select>

    <Select
      v-if="def.needsKey"
      :model-value="modelValue.key"
      @update:model-value="(k) => update({ key: k })"
    >
      <SelectTrigger class="h-9 w-full sm:w-44">
        <SelectValue :placeholder="$t('campaign.segment.pickAttribute')" />
      </SelectTrigger>
      <SelectContent>
        <SelectItem v-for="a in attributes" :key="a.key" :value="a.key">{{ a.name }}</SelectItem>
      </SelectContent>
    </Select>

    <Select :model-value="modelValue.op" @update:model-value="(op) => update({ op })">
      <SelectTrigger class="h-9 w-full sm:w-44" data-testid="condition-op">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem v-for="op in def.ops" :key="op" :value="op">
          {{ $t(`campaign.segment.op.${op}`) }}
        </SelectItem>
      </SelectContent>
    </Select>

    <template v-if="needsValue(modelValue)">
      <div v-if="def.input === 'tag'" class="w-full sm:w-56">
        <SelectTagCombobox
          value-field="id"
          :model-value="modelValue.value"
          @update:model-value="(v) => update({ value: v })"
        />
      </div>
      <Select
        v-else-if="def.input === 'channel' || def.input === 'consent'"
        :model-value="modelValue.value"
        @update:model-value="(v) => update({ value: v })"
      >
        <SelectTrigger class="h-9 w-full sm:w-44" data-testid="condition-value">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem v-for="v in def.input === 'channel' ? CHANNELS : CONSENTS" :key="v" :value="v">
            {{ def.input === 'channel' ? $t(`campaign.segment.channel.${v}`) : $t(`contact.marketing.status.${v}`) }}
          </SelectItem>
        </SelectContent>
      </Select>
      <div v-else-if="def.input === 'country'" class="w-full sm:w-56">
        <ComboBox
          :model-value="modelValue.value"
          :items="countryOptions"
          :placeholder="$t('globals.terms.select')"
          button-class="bg-transparent w-full"
          @update:model-value="(v) => update({ value: v })"
        >
          <template #item="{ item }"><span class="mr-2">{{ item.emoji }}</span>{{ item.label }}</template>
          <template #selected="{ selected }">
            <span v-if="selected">{{ selected.emoji }} {{ selected.label }}</span>
          </template>
        </ComboBox>
      </div>
      <div v-else-if="def.input === 'days'" class="flex items-center gap-2">
        <Input
          type="number"
          min="1"
          max="3650"
          class="h-9 w-24"
          data-testid="condition-days"
          :model-value="modelValue.value"
          @update:model-value="(v) => update({ value: String(v) })"
        />
        <span class="text-sm text-muted-foreground">{{ $t('campaign.segment.days') }}</span>
      </div>
      <Input
        v-else
        class="h-9 w-full sm:w-56"
        :model-value="modelValue.value"
        @update:model-value="(v) => update({ value: v })"
      />
    </template>

    <Button variant="ghost" size="icon" class="h-9 w-9 max-sm:ml-auto" :aria-label="$t('globals.messages.delete')" @click="emit('remove')">
      <X class="h-4 w-4" />
    </Button>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { X } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import ComboBox from '@shared-ui/components/ui/combobox/ComboBox.vue'
import { countryOptions } from '@shared-ui/constants/countries.js'
import SelectTagCombobox from '@main/components/combobox/SelectTagCombobox.vue'
import { CHANNELS, CONSENTS, FIELDS, changeField, needsValue } from './segmentRules.js'

const props = defineProps({
  modelValue: { type: Object, required: true },
  attributes: { type: Array, default: () => [] }
})
const emit = defineEmits(['update:modelValue', 'remove'])

const def = computed(() => FIELDS[props.modelValue.field] || FIELDS.tag)
const update = (patch) => emit('update:modelValue', { ...props.modelValue, ...patch })
</script>
