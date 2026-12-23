<script setup lang="ts">
import { useAction } from '../actions';
import { api, type Device, type Group, type Message } from '../api';
import { formatChat, isGroupJID, summarize } from '../format';

const props = defineProps<{ device?: Device; group?: Group; chat: string }>();
const replyTo = defineModel<Message>('replyTo');

const isGroup = computed(() => isGroupJID(props.chat));
const deviceJID = computed(() => (props.device?.phone ? `${props.device.phone}@s.whatsapp.net` : ''));
const members = computed(() => (props.group?.participants ?? []).filter((p) => p.jid !== deviceJID.value));

const CUSTOM = '__custom__';
const selectedSender = ref(CUSTOM);
const customPhone = ref('');
const groupSenderName = ref('');
const memberItems = computed(() => [
  ...members.value.map((m) => ({
    label: m.display_name ? `${m.display_name} (${formatChat(m.jid)})` : formatChat(m.jid),
    value: m.jid,
  })),
  { label: 'Nomor lain…', value: CUSTOM },
]);

watch(
  members,
  (list) => {
    if (!isGroup.value) return;
    if (selectedSender.value === CUSTOM && !customPhone.value && list.length) {
      selectedSender.value = list[0]!.jid;
      groupSenderName.value = list[0]!.display_name;
    } else if (selectedSender.value !== CUSTOM && !list.some((m) => m.jid === selectedSender.value)) {
      selectedSender.value = list[0]?.jid ?? CUSTOM;
      groupSenderName.value = list[0]?.display_name ?? '';
    }
  },
  { immediate: true },
);

watch(selectedSender, (value) => {
  if (value === CUSTOM) {
    groupSenderName.value = '';
    return;
  }
  const found = members.value.find((m) => m.jid === value);
  groupSenderName.value = found?.display_name ?? '';
});

const customDigits = computed(() => customPhone.value.replace(/[\s+()-]/g, ''));
const effectiveSender = computed(() => (selectedSender.value === CUSTOM ? customDigits.value : selectedSender.value));
const validSender = computed(() => !isGroup.value || (selectedSender.value !== CUSTOM ? true : /^[1-9]\d{7,14}$/.test(customDigits.value)));

const body = ref('');
const file = ref<File | null>(null);
const sending = ref(false);
const name = useLocalStorage('wapit-customer-name', '');
const picker = useTemplateRef('picker');
const input = useTemplateRef('input');

const run = useAction();
async function send() {
  if (sending.value || !validSender.value || (!body.value.trim() && !file.value)) return;
  const form = new FormData();
  form.set('device', props.device!.id);
  form.set('chat', props.chat);
  if (isGroup.value) {
    form.set('sender', effectiveSender.value);
    form.set('name', groupSenderName.value);
  } else {
    form.set('name', name.value);
  }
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
      Device ini belum terpasang, jadi {{ isGroup ? 'anggota grup' : 'pelanggan' }} belum bisa membalas.
      <a href="#device" class="text-primary underline">Simulasikan scan</a>
    </p>
    <form v-else class="space-y-2" @submit.prevent="send">
      <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
        <div v-if="isGroup" class="flex flex-wrap items-center gap-2">
          <span>Kirim sebagai</span>
          <USelect v-if="members.length" v-model="selectedSender" :items="memberItems" size="xs" aria-label="Pilih anggota grup" class="min-w-44" />
          <UInput v-if="selectedSender === CUSTOM" v-model="customPhone" type="tel" size="xs" placeholder="6281234567890" aria-label="Nomor pengirim" class="w-36" />
          <UInput v-model="groupSenderName" size="xs" placeholder="Nama pengirim" maxlength="60" aria-label="Nama pengirim" class="w-36" />
        </div>
        <label v-else class="flex items-center gap-2">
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
        <UTextarea
          ref="input"
          v-model="body"
          :rows="1"
          autoresize
          :maxrows="6"
          :placeholder="isGroup ? 'Tulis pesan anggota grup' : 'Tulis balasan pelanggan'"
          :aria-label="isGroup ? 'Pesan anggota grup' : 'Balasan pelanggan'"
          class="flex-1"
          @keydown.enter="onEnter"
        />
        <UButton type="submit" icon="i-lucide-send-horizontal" aria-label="Kirim balasan" :loading="sending" :disabled="!validSender" />
      </div>
    </form>
  </div>
</template>
