<template>
  <div class="mt-5 grid grid-cols-2 gap-2">
    <div
      class="flex min-w-0 flex-col rounded-xl p-3 bg-gray-50/80 dark:bg-dark-900/40 border border-gray-100 dark:border-dark-700/50"
    >
      <div
        class="flex items-center gap-1.5 text-[10px] font-semibold tracking-wider text-gray-400"
        :class="{ uppercase: primaryIcon }"
      >
        <Icon v-if="primaryIcon" :name="primaryIcon" size="xs" class="shrink-0" />
        <span>{{ primaryLabel }}</span>
      </div>
      <div class="mt-auto pt-1.5 text-lg font-bold font-mono tabular-nums text-gray-900 dark:text-gray-100">
        {{ primaryValue }}<span v-if="primaryUnit" class="text-xs font-normal text-gray-400 ml-0.5">{{ primaryUnit }}</span>
      </div>
    </div>
    <div
      class="flex min-w-0 flex-col rounded-xl p-3 bg-gray-50/80 dark:bg-dark-900/40 border border-gray-100 dark:border-dark-700/50"
    >
      <div
        class="flex items-center gap-1.5 text-[10px] font-semibold tracking-wider text-gray-400"
        :class="{ uppercase: secondaryIcon }"
      >
        <Icon v-if="secondaryIcon" :name="secondaryIcon" size="xs" class="shrink-0" />
        <span>{{ secondaryLabel }}</span>
      </div>
      <div class="mt-auto pt-1.5 text-lg font-bold font-mono tabular-nums text-gray-900 dark:text-gray-100">
        {{ secondaryValue }}<span v-if="secondaryUnit" class="text-xs font-normal text-gray-400 ml-0.5">{{ secondaryUnit }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'

defineProps<{
  primaryLabel: string
  primaryValue: string
  primaryUnit: string
  primaryIcon?: 'bolt' | 'globe'
  secondaryLabel: string
  secondaryValue: string
  secondaryUnit: string
  secondaryIcon?: 'bolt' | 'globe'
}>()
</script>
