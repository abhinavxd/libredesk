<template>
  <span
    class="inline-flex items-center gap-1 rounded-md bg-success/10 px-1.5 py-0.5 text-xs font-medium text-success"
    :title="$t('report.liveHint')"
  >
    <span class="size-1.5 rounded-full bg-success" aria-hidden="true"></span>
    {{ $t('report.live') }}
  </span>
</template>
