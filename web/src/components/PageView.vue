<script setup lang="ts">
defineProps<{ title: string; description: string }>();
</script>

<template>
  <div class="h-full overflow-y-auto bg-default">
    <div class="mx-auto max-w-4xl p-4 sm:p-6">
      <header class="mb-6 flex flex-wrap items-start justify-between gap-3">
        <div class="max-w-prose">
          <h1 class="text-xl font-semibold text-highlighted">{{ title }}</h1>
          <p class="mt-1 text-sm text-muted">{{ description }}</p>
        </div>
        <slot name="actions" />
      </header>
      <slot />
    </div>
  </div>
</template>
