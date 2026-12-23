<script setup lang="ts">
import type { DropdownMenuItem } from '@nuxt/ui';
import { useAction } from '../actions';
import { api, type Message, type Receipt } from '../api';
import { formatChat, formatSize, formatTime, senderColor, summarize } from '../format';
import WhatsappText from './WhatsappText';

const props = defineProps<{ message: Message; quoted?: Message; isGroup?: boolean }>();
const emit = defineEmits<{ detail: []; reply: [] }>();

const outgoing = computed(() => props.message.direction === 'out');
const media = computed(() => props.message.media);
const source = computed(() => (media.value?.file ? `/statics/media/${media.value.file}` : media.value?.url));
const mapLink = computed(() => `https://www.google.com/maps?q=${encodeURIComponent(props.message.body.replace(' ', ''))}`);
const receipts: Record<Receipt, { icon: string; label: string; class: string }> = {
  sent: { icon: 'i-lucide-check', label: 'Terkirim', class: 'text-muted' },
  delivered: { icon: 'i-lucide-check-check', label: 'Tersampaikan', class: 'text-muted' },
  read: { icon: 'i-lucide-check-check', label: 'Dibaca', class: 'text-info' },
};

const run = useAction();
const acknowledge = (status: Receipt) => run(() => api('POST', `/messages/${props.message.id}/receipt`, { status }));

const items = computed<DropdownMenuItem[][]>(() => [
  outgoing.value
    ? [
        { label: 'Tandai tersampaikan', icon: 'i-lucide-check-check', disabled: props.message.status !== 'sent', onSelect: () => void acknowledge('delivered') },
        { label: 'Tandai dibaca', icon: 'i-lucide-eye', disabled: props.message.status === 'read', onSelect: () => void acknowledge('read') },
      ]
    : [],
  [
    { label: props.isGroup ? 'Balas sebagai anggota' : 'Balas sebagai pelanggan', icon: 'i-lucide-reply', onSelect: () => emit('reply') },
    { label: 'Lihat detail', icon: 'i-lucide-braces', onSelect: () => emit('detail') },
  ],
]);

const quotedText = computed(() => {
  if (!props.quoted) return 'Pesan yang dikutip tidak ada di Wapit';
  const summary = summarize(props.quoted);
  if (props.isGroup && props.quoted.direction === 'in' && props.quoted.sender) {
    return `${props.quoted.sender_name || formatChat(props.quoted.sender)}: ${summary}`;
  }

  return summary;
});
</script>

<template>
  <div class="group flex items-start gap-1" :class="outgoing ? 'flex-row-reverse' : ''">
    <div
      class="max-w-[85%] min-w-24 rounded-xl px-3 py-2 text-sm shadow-xs sm:max-w-[70%]"
      :class="outgoing ? 'rounded-tr-sm bg-primary/15' : 'rounded-tl-sm bg-default'"
    >
      <p v-if="!outgoing && isGroup && message.sender" class="mb-0.5 flex flex-wrap items-baseline gap-x-1.5 text-xs">
        <span class="font-semibold" :class="senderColor(message.sender)">{{ message.sender_name || formatChat(message.sender) }}</span>
        <span v-if="message.sender_name" class="text-muted">{{ formatChat(message.sender) }}</span>
      </p>
      <p v-if="message.reply_to" class="mb-1 truncate rounded-md border-l-4 border-primary bg-elevated/60 px-2 py-1 text-xs text-muted">
        {{ quotedText }}
      </p>
      <template v-if="media && source">
        <a v-if="message.type === 'image' || message.type === 'sticker'" :href="source" target="_blank" rel="noopener noreferrer">
          <img
            :src="source"
            :alt="media.name || 'Gambar terlampir'"
            class="mb-1 rounded-lg object-contain"
            :class="message.type === 'sticker' ? 'size-32' : 'max-h-72 min-h-10'"
          />
        </a>
        <video v-else-if="message.type === 'video'" :src="source" controls preload="metadata" class="mb-1 max-h-72 rounded-lg" />
        <audio v-else-if="message.type === 'audio'" :src="source" controls preload="metadata" class="mb-1 max-w-full" />
        <a v-else :href="source" target="_blank" rel="noopener noreferrer" class="mb-1 flex items-center gap-2 rounded-lg bg-elevated/60 p-2 hover:bg-elevated">
          <UIcon name="i-lucide-file-text" class="size-7 shrink-0 text-muted" />
          <span class="min-w-0">
            <span class="block truncate font-medium">{{ media.name || media.url }}</span>
            <span v-if="media.size" class="text-xs text-muted">{{ formatSize(media.size) }}</span>
          </span>
        </a>
      </template>

      <a v-if="message.type === 'location'" :href="mapLink" target="_blank" rel="noopener noreferrer" class="flex items-center gap-2 text-primary underline">
        <UIcon name="i-lucide-map-pin" class="size-5 shrink-0" />{{ message.body }}
      </a>
      <div v-else-if="message.type === 'contact'" class="flex items-center gap-2">
        <UIcon name="i-lucide-contact" class="size-6 shrink-0 text-muted" /><span class="whitespace-pre-line">{{ message.body }}</span>
      </div>
      <WhatsappText v-else-if="message.body" :text="message.body" />

      <div class="mt-1 flex items-center justify-end gap-1 text-xs text-muted">
        <time :datetime="message.created_at">{{ formatTime(message.created_at) }}</time>
        <UTooltip v-if="outgoing" :text="receipts[message.status].label">
          <UIcon :name="receipts[message.status].icon" :aria-label="receipts[message.status].label" class="size-4" :class="receipts[message.status].class" />
        </UTooltip>
      </div>
    </div>

    <UDropdownMenu :items="items" :content="{ align: outgoing ? 'end' : 'start' }">
      <UButton
        icon="i-lucide-ellipsis-vertical"
        color="neutral"
        variant="ghost"
        size="xs"
        aria-label="Menu pesan"
        class="opacity-60 group-hover:opacity-100 focus-visible:opacity-100 data-[state=open]:opacity-100"
      />
    </UDropdownMenu>
  </div>
</template>
