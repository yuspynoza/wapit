<script setup lang="ts">
import { useAction, useConfirm } from '../actions';
import { api, query, type Device, type Message } from '../api';
import { formatChat, formatDay, formatFull } from '../format';
import { useLive } from '../live';
import JsonBlock from './JsonBlock.vue';
import MessageBubble from './MessageBubble.vue';
import ReplyBox from './ReplyBox.vue';

const props = defineProps<{ device?: Device; deviceId: string; chat: string }>();
const emit = defineEmits<{ back: [] }>();

const { data: messages, error } = useLive<Message[]>(['messages'], () => api('GET', `/messages${query({ device: props.deviceId, chat: props.chat })}`));

const days = computed(() => {
  const groups: { label: string; messages: Message[] }[] = [];
  for (const message of messages.value ?? []) {
    const label = formatDay(message.created_at);
    if (groups.at(-1)?.label !== label) groups.push({ label, messages: [] });
    groups.at(-1)!.messages.push(message);
  }

  return groups;
});

const byId = computed(() => new Map(messages.value?.map((message) => [message.id, message])));

const visibility = useDocumentVisibility();
watch([messages, visibility], () => {
  if (messages.value?.length && visibility.value === 'visible') {
    api('POST', '/chats/seen', { device: props.deviceId, chat: props.chat }).catch(() => {});
  }
});

// New messages scroll into view, unless the reader went up to older ones.
const list = useTemplateRef('list');
let atBottom = true;
const onScroll = () => (atBottom = list.value!.scrollHeight - list.value!.scrollTop - list.value!.clientHeight < 80);
const stick = () => atBottom && list.value?.scrollTo({ top: list.value.scrollHeight });
watch(messages, stick, { flush: 'post' });

const replyTo = ref<Message>();
const detail = ref<Message>();
const detailOpen = ref(false);
function showDetail(message: Message) {
  detail.value = message;
  detailOpen.value = true;
}

const run = useAction();
const confirm = useConfirm();
async function clear() {
  const sure = await confirm({ title: 'Hapus percakapan?', description: `Semua pesan dengan ${formatChat(props.chat)} akan dihapus dari Wapit.`, action: 'Hapus' });
  if (sure && (await run(() => api('DELETE', `/messages${query({ device: props.deviceId, chat: props.chat })}`)))) emit('back');
}
</script>

<template>
  <section class="flex h-full min-w-0 flex-1 flex-col" :aria-label="`Percakapan ${formatChat(chat)}`">
    <header class="flex items-center gap-2 border-b border-default bg-elevated px-3 py-2">
      <UButton icon="i-lucide-arrow-left" color="neutral" variant="ghost" aria-label="Kembali ke daftar" class="md:hidden" @click="emit('back')" />
      <div class="min-w-0 flex-1">
        <h2 class="truncate font-medium text-highlighted">{{ formatChat(chat) }}</h2>
        <p class="truncate text-xs text-muted">Dari {{ deviceId }}{{ device?.phone ? ` (${formatChat(device.phone)})` : '' }}</p>
      </div>
      <UButton v-if="messages?.length" icon="i-lucide-trash-2" color="neutral" variant="ghost" aria-label="Hapus percakapan" @click="clear" />
    </header>

    <div ref="list" class="min-h-0 flex-1 overflow-y-auto p-4" @scroll.passive="onScroll" @load.capture="stick">
      <UAlert v-if="error" color="error" variant="subtle" :title="error" />
      <UEmpty v-else-if="messages && !messages.length" variant="naked" icon="i-lucide-message-circle" title="Belum ada pesan" description="Tulis di bawah untuk mengirim pesan sebagai pelanggan." />
      <div v-for="day in days" :key="day.label" class="space-y-2">
        <p class="sticky top-0 z-10 mx-auto my-3 w-fit rounded-md bg-elevated px-2 py-1 text-xs text-muted shadow-xs">{{ day.label }}</p>
        <MessageBubble v-for="message in day.messages" :key="message.id" :message="message" :quoted="byId.get(message.reply_to)" @detail="showDetail(message)" @reply="replyTo = message" />
      </div>
    </div>

    <ReplyBox v-model:reply-to="replyTo" :device="device" :chat="chat" />

    <USlideover v-model:open="detailOpen" title="Detail pesan" :description="detail && formatFull(detail.created_at)">
      <template #body>
        <div v-if="detail" class="space-y-5">
          <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
            <dt class="text-muted">ID</dt>
            <dd class="font-mono text-xs break-all">{{ detail.id }}</dd>
            <dt class="text-muted">Jenis</dt>
            <dd>{{ detail.type }}</dd>
            <dt class="text-muted">Device</dt>
            <dd class="break-all">{{ detail.device_id }}</dd>
            <dt class="text-muted">Chat</dt>
            <dd class="break-all">{{ detail.chat }}</dd>
          </dl>
          <template v-if="detail.direction === 'out'">
            <JsonBlock title="Isi request" :value="detail.request" />
            <JsonBlock title="Header request" :value="detail.headers" />
          </template>
          <p v-else class="text-sm text-muted">Pesan ini ditulis di Wapit sebagai pelanggan. Payload yang diterima aplikasi ada di halaman Webhook.</p>
        </div>
      </template>
    </USlideover>
  </section>
</template>
