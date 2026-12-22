<script setup lang="ts">
import { useAction } from '../actions';
import { api, type Device, type Message } from '../api';
import { summarize } from '../format';

const props = defineProps<{ device?: Device; chat: string }>();
const replyTo = defineModel<Message>('replyTo');

const body = ref('');
const file = ref<File | null>(null);
const sending = ref(false);
const name = useLocalStorage('wapit-customer-name', '');
const picker = useTemplateRef('picker');
const input = useTemplateRef('input');

const run = useAction();
async function send() {
  if (sending.value || (!body.value.trim() && !file.value)) return;
  const form = new FormData();
  form.set('device', props.device!.id);
  form.set('chat', props.chat);
  form.set('name', name.value);
  form.set('body', body.value);
  if (replyTo.value) form.set('reply_to', replyTo.value.id);
  if (file.value) form.set('file', file.value);
  sending.value = true;
  if (await run(() => api('POST', '/messages', form))) {
    body.value = '';
    file.value = null;
    replyTo.value = undefined;
  }
  sending.value = false;
}

function onEnter(event: KeyboardEvent) {
  if (event.shiftKey || event.isComposing) return;
  event.preventDefault();
  void send();
}

function pick(event: Event) {
  const element = event.target as HTMLInputElement;
  file.value = element.files?.[0] ?? null;
  element.value = '';
}

watch(replyTo, (message) => message && input.value?.textareaRef?.focus());
</script>

<template>
  <div class="border-t border-default bg-elevated p-3">
    <p v-if="!device?.phone" class="text-center text-sm text-muted">
      Device ini belum terpasang, jadi pelanggan belum bisa membalas. <a href="#device" class="text-primary underline">Simulasikan scan</a>
    </p>
    <form v-else class="space-y-2" @submit.prevent="send">
      <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
        <label class="flex items-center gap-2">
          Balas sebagai
          <UInput v-model="name" size="xs" placeholder="Nama pelanggan" maxlength="60" />
        </label>
        <span v-if="!device.webhook_url">Webhook belum diatur: balasan hanya tampil di sini.</span>
      </div>
      <div v-if="replyTo" class="flex items-center gap-2 rounded-md border-l-4 border-primary bg-default px-2 py-1 text-xs">
        <span class="min-w-0 flex-1 truncate">{{ summarize(replyTo) }}</span>
        <UButton icon="i-lucide-x" size="xs" color="neutral" variant="ghost" aria-label="Batal mengutip" @click="replyTo = undefined" />
      </div>
      <div v-if="file" class="flex items-center gap-2 rounded-md bg-default px-2 py-1 text-xs">
        <UIcon name="i-lucide-paperclip" class="size-4 text-muted" />
        <span class="min-w-0 flex-1 truncate">{{ file.name }}</span>
        <UButton icon="i-lucide-x" size="xs" color="neutral" variant="ghost" aria-label="Hapus lampiran" @click="file = null" />
      </div>
      <div class="flex items-end gap-2">
        <input ref="picker" type="file" class="hidden" @change="pick" />
        <UButton icon="i-lucide-paperclip" color="neutral" variant="ghost" aria-label="Lampirkan file" @click="picker?.click()" />
        <UTextarea ref="input" v-model="body" :rows="1" autoresize :maxrows="6" placeholder="Tulis balasan pelanggan" aria-label="Balasan pelanggan" class="flex-1" @keydown.enter="onEnter" />
        <UButton type="submit" icon="i-lucide-send-horizontal" aria-label="Kirim balasan" :loading="sending" />
      </div>
    </form>
  </div>
</template>
