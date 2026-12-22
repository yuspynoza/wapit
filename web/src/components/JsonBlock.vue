<script setup lang="ts">
import { prettyJSON } from '../format';

const props = defineProps<{ title: string; value: unknown }>();
const text = computed(() => prettyJSON(props.value));
const { copy, copied } = useClipboard({ legacy: true });
</script>

<template>
  <section>
    <div class="mb-1 flex items-center justify-between">
      <h3 class="text-sm font-medium text-highlighted">{{ title }}</h3>
      <UButton
        :icon="copied ? 'i-lucide-check' : 'i-lucide-copy'"
        :label="copied ? 'Tersalin' : 'Salin'"
        size="xs"
        color="neutral"
        variant="ghost"
        @click="copy(text)"
      />
    </div>
    <pre class="max-h-96 overflow-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">{{ text }}</pre>
  </section>
</template>
