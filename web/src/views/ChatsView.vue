<script setup lang="ts">
import { useAction, useConfirm } from '../actions';
import { api, query, type Chat, type Device, type Group } from '../api';
import ChatThread from '../components/ChatThread.vue';
import { formatChat, formatWhen, isGroupJID, summarize } from '../format';
import { useLive } from '../live';

const props = defineProps<{ devices?: Device[]; groups?: Group[]; initialChat?: { device_id: string; chat: string } }>();

const ALL = '*';
const device = ref(ALL);
const deviceFilter = computed(() => (device.value === ALL ? '' : device.value));
const deviceItems = computed(() => [{ label: 'Semua device', value: ALL }, ...(props.devices ?? []).map(({ id }) => ({ label: id, value: id }))]);
watch(() => props.devices, (devices) => {
  if (devices && deviceFilter.value && !devices.some(({ id }) => id === device.value)) device.value = ALL;
});

const search = ref('');
const searched = refDebounced(search, 200);
const { data: chats, error } = useLive<Chat[]>(
  ['messages', 'groups'],
  () => api('GET', `/chats${query({ device: deviceFilter.value, search: searched.value })}`),
  [deviceFilter, searched],
);

const groupMap = computed(() => new Map((props.groups ?? []).map((g) => [`${g.device_id}/${g.jid}`, g])));
const selected = ref<{ device_id: string; chat: string }>();
const selectedGroup = computed(() => (selected.value ? groupMap.value.get(`${selected.value.device_id}/${selected.value.chat}`) : undefined));
const isSelected = (chat: Chat) => chat.device_id === selected.value?.device_id && chat.chat === selected.value.chat;

watch(
  () => props.initialChat,
  (target) => {
    if (!target) return;
    if (deviceFilter.value && deviceFilter.value !== target.device_id) device.value = ALL;
    selected.value = { device_id: target.device_id, chat: target.chat };
  },
  { immediate: true },
);

function chatTitle(chat: Chat) {
  return chat.name || groupMap.value.get(`${chat.device_id}/${chat.chat}`)?.name || formatChat(chat.chat);
}

function chatPreview(chat: Chat) {
  const summary = summarize(chat.last);
  if (isGroupJID(chat.chat) && chat.last.direction === 'in' && chat.last.sender) {
    return `${chat.last.sender_name || formatChat(chat.last.sender)}: ${summary}`;
  }

  return summary;
}

const composing = ref(false);
const draft = reactive({ kind: 'phone' as 'phone' | 'group', device: '', phone: '', group: '' });
const pairedDevices = computed(() => (props.devices ?? []).filter(({ phone }) => phone).map(({ id }) => id));
const deviceGroups = computed(() => (props.groups ?? []).filter((g) => g.device_id === draft.device));
const deviceGroupItems = computed(() => deviceGroups.value.map((g) => ({ label: g.name, value: g.jid })));
const digits = computed(() => draft.phone.replace(/[\s+()-]/g, ''));
const validPhone = computed(() => /^[1-9]\d{7,14}$/.test(digits.value));
const canStartChat = computed(() => Boolean(draft.device && (draft.kind === 'group' ? draft.group : validPhone.value)));
const composeKinds = [
  { label: 'Nomor pribadi', value: 'phone' },
  { label: 'Grup', value: 'group' },
];

watch(
  () => draft.device,
  () => {
    if (!deviceGroups.value.some((g) => g.jid === draft.group)) draft.group = deviceGroups.value[0]?.jid ?? '';
  },
);

function compose() {
  draft.device = deviceFilter.value && pairedDevices.value.includes(deviceFilter.value) ? deviceFilter.value : (pairedDevices.value[0] ?? '');
  draft.kind = 'phone';
  draft.phone = '';
  draft.group = (props.groups ?? []).find((g) => g.device_id === draft.device)?.jid ?? '';
  composing.value = true;
}
function startChat() {
  if (!canStartChat.value) return;
  selected.value = {
    device_id: draft.device,
    chat: draft.kind === 'group' ? draft.group : `${digits.value}@s.whatsapp.net`,
  };
  composing.value = false;
}

const run = useAction();
const confirm = useConfirm();
async function clear() {
  const scope = deviceFilter.value ? `dari device ${deviceFilter.value}` : 'dari semua device';
  const sure = await confirm({ title: 'Hapus semua pesan?', description: `Semua pesan ${scope} akan dihapus dari Wapit, termasuk lampirannya.`, action: 'Hapus semua' });
  if (sure && (await run(() => api('DELETE', `/messages${query({ device: deviceFilter.value })}`), 'Pesan dihapus.'))) selected.value = undefined;
}
</script>

<template>
  <div class="flex h-full">
    <aside class="h-full w-full shrink-0 flex-col border-r border-default bg-default md:flex md:w-88" :class="selected ? 'hidden' : 'flex'" aria-label="Daftar percakapan">
      <div class="space-y-2 border-b border-default p-3">
        <div class="flex items-center justify-between">
          <h1 class="text-lg font-semibold text-highlighted">Pesan</h1>
          <div class="flex gap-1">
            <UTooltip text="Pesan masuk dari nomor lain">
              <UButton icon="i-lucide-message-square-plus" color="neutral" variant="ghost" aria-label="Pesan masuk dari nomor lain" :disabled="!pairedDevices.length" @click="compose" />
            </UTooltip>
            <UTooltip text="Hapus semua pesan">
              <UButton icon="i-lucide-trash-2" color="neutral" variant="ghost" aria-label="Hapus semua pesan" :disabled="!chats?.length || !!searched" @click="clear" />
            </UTooltip>
          </div>
        </div>
        <USelect v-if="(devices?.length ?? 0) > 1" v-model="device" :items="deviceItems" icon="i-lucide-smartphone" aria-label="Device" class="w-full" />
        <UInput v-model="search" type="search" icon="i-lucide-search" placeholder="Cari isi pesan, nomor, atau grup" aria-label="Cari pesan" class="w-full" />
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto">
        <UAlert v-if="error" color="error" variant="subtle" :title="error" class="rounded-none" />
        <UEmpty v-else-if="chats && !chats.length && searched" variant="naked" icon="i-lucide-search-x" title="Tidak ada yang cocok" :description="`Tidak ada pesan, nomor, atau grup yang memuat “${searched}”.`" />
        <UEmpty
          v-else-if="chats && !chats.length"
          variant="naked"
          icon="i-lucide-inbox"
          title="Belum ada pesan"
          :description="devices?.length ? 'Pesan yang dikirim aplikasi muncul di sini.' : 'Arahkan GOWA_URL aplikasi ke alamat halaman ini, lalu hubungkan nomor dari aplikasi.'"
        />
        <ul>
          <li v-for="chat in chats" :key="`${chat.device_id}/${chat.chat}`">
            <button
              type="button"
              :aria-current="isSelected(chat) || undefined"
              class="flex w-full flex-col gap-0.5 border-b border-muted px-3 py-2.5 text-left -outline-offset-2 outline-primary hover:bg-elevated/60 focus-visible:outline-2 aria-[current=true]:bg-primary/10"
              @click="selected = { device_id: chat.device_id, chat: chat.chat }"
            >
              <span class="flex w-full items-baseline justify-between gap-2">
                <span class="flex min-w-0 items-center gap-1.5 font-medium text-highlighted">
                  <UIcon v-if="isGroupJID(chat.chat)" name="i-lucide-users" class="size-3.5 shrink-0 text-primary" aria-label="Grup" />
                  <span class="truncate">{{ chatTitle(chat) }}</span>
                </span>
                <time :datetime="chat.last.created_at" class="shrink-0 text-xs" :class="chat.unseen ? 'text-primary' : 'text-muted'">{{ formatWhen(chat.last.created_at) }}</time>
              </span>
              <span class="flex w-full items-center gap-2 text-sm text-muted">
                <UIcon v-if="chat.last.direction === 'in'" name="i-lucide-corner-down-left" class="size-3.5 shrink-0" aria-label="Dari pelanggan" />
                <span class="flex-1 truncate">{{ chatPreview(chat) }}</span>
                <UBadge v-if="chat.unseen" :label="String(chat.unseen)" size="sm" class="rounded-full" />
              </span>
              <span v-if="!deviceFilter && (devices?.length ?? 0) > 1" class="truncate text-xs text-dimmed">{{ chat.device_id }}</span>
            </button>
          </li>
        </ul>
      </div>
    </aside>

    <ChatThread
      v-if="selected"
      :key="`${selected.device_id}/${selected.chat}`"
      :device="devices?.find(({ id }) => id === selected?.device_id)"
      :group="selectedGroup"
      :device-id="selected.device_id"
      :chat="selected.chat"
      @back="selected = undefined"
    />
    <div v-else class="hidden flex-1 items-center justify-center md:flex">
      <UEmpty variant="naked" icon="i-lucide-messages-square" title="Pilih percakapan" description="Tidak ada pesan yang benar-benar dikirim ke WhatsApp." />
    </div>

    <UModal v-model:open="composing" title="Pesan masuk" description="Mulai percakapan sebagai pelanggan atau anggota grup yang menghubungi aplikasi lebih dulu." :ui="{ footer: 'justify-end' }">
      <template #body>
        <form id="new-chat" class="space-y-4" @submit.prevent="startChat">
          <UFormField label="Device penerima"><USelect v-model="draft.device" :items="pairedDevices" class="w-full" /></UFormField>
          <URadioGroup v-model="draft.kind" legend="Tujuan" :items="composeKinds" orientation="horizontal" />
          <UFormField v-if="draft.kind === 'phone'" label="Nomor pelanggan" help="Format internasional, tanpa angka 0 di depan.">
            <UInput v-model="draft.phone" type="tel" placeholder="6281234567890" autofocus class="w-full" />
          </UFormField>
          <UFormField v-else label="Pilih grup">
            <USelect v-if="deviceGroupItems.length" v-model="draft.group" :items="deviceGroupItems" class="w-full" />
            <p v-else class="text-sm text-muted">
              Belum ada grup di device ini. <a href="#grup" class="text-primary underline" @click="composing = false">Buat grup dulu</a>
            </p>
          </UFormField>
        </form>
      </template>
      <template #footer>
        <UButton type="submit" form="new-chat" label="Buka percakapan" :disabled="!canStartChat" />
      </template>
    </UModal>
  </div>
</template>
