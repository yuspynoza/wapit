<script setup lang="ts">
defineProps<{ title: string; description: string; action: string }>();
const emit = defineEmits<{ close: [confirmed: boolean] }>();
</script>

<template>
  <UModal :title="title" :description="description" :close="{ onClick: () => emit('close', false) }" :ui="{ footer: 'justify-end' }">
    <template #footer>
      <UButton label="Batal" color="neutral" variant="outline" @click="emit('close', false)" />
      <UButton :label="action" color="error" @click="emit('close', true)" />
    </template>
  </UModal>
</template>
