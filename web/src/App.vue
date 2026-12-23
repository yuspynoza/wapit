<script setup lang="ts">
import { id } from '@nuxt/ui/locale';
import { api, faultLabels, type Chat, type Device, type Fault, type Group } from './api';
import { useAction } from './actions';
import { connected, useLive } from './live';
import ChatsView from './views/ChatsView.vue';
import DevicesView from './views/DevicesView.vue';
import FaultsView from './views/FaultsView.vue';
import GroupsView from './views/GroupsView.vue';
import RequestsView from './views/RequestsView.vue';
import WebhooksView from './views/WebhooksView.vue';

const views = [
  { key: 'pesan', label: 'Pesan', icon: 'i-lucide-messages-square', component: ChatsView },
  { key: 'grup', label: 'Grup', icon: 'i-lucide-users', component: GroupsView },
  { key: 'device', label: 'Device', icon: 'i-lucide-smartphone', component: DevicesView },
  { key: 'error', label: 'Error', icon: 'i-lucide-bug', component: FaultsView },
  { key: 'webhook', label: 'Webhook', icon: 'i-lucide-webhook', component: WebhooksView },
  { key: 'request', label: 'Request', icon: 'i-lucide-scroll-text', component: RequestsView },
];

const hash = ref(location.hash.slice(1));
useEventListener(window, 'hashchange', () => (hash.value = location.hash.slice(1)));
const view = computed(() => views.find((item) => item.key === hash.value) ?? views[0]!);

const { data: devices, error } = useLive<Device[]>(['devices'], () => api('GET', '/devices'));
const { data: groups } = useLive<Group[]>(['groups'], () => api('GET', '/groups'));
const { data: chats } = useLive<Chat[]>(['messages', 'groups'], () => api('GET', '/chats'));
const { data: faults } = useLive<Fault[]>(['faults'], () => api('GET', '/faults'));
const unseen = computed(() => chats.value?.reduce((sum, chat) => sum + chat.unseen, 0) ?? 0);
useTitle(computed(() => (unseen.value ? `(${unseen.value}) Wapit` : 'Wapit')));

const initialChat = ref<{ device_id: string; chat: string }>();
function openChat(target: { device_id: string; chat: string }) {
  initialChat.value = target;
  location.hash = '#pesan';
  hash.value = 'pesan';
}

const badges = computed<Record<string, number>>(() => ({
  pesan: unseen.value,
  device: devices.value?.filter((device) => !device.phone).length ?? 0,
  error: faults.value?.length ?? 0,
}));

const faultSummary = computed(() =>
  faults.value?.map((fault) => {
    const turns = fault.remaining === null ? 'sampai dimatikan' : `${fault.remaining} pengiriman lagi`;
    const delay = fault.kind === 'slow' ? ` ${fault.delay_seconds} detik` : '';

    return `${faultLabels[fault.kind]}${delay} · ${fault.device_id || 'semua device'} · ${turns}`;
  }),
);

const run = useAction();
const stopFaults = () => run(() => Promise.all(faults.value!.map((fault) => api('DELETE', `/faults/${fault.id}`))), 'Simulasi error dimatikan.');
</script>

<template>
  <UApp :locale="id" :toaster="{ position: 'top-center', duration: 3000 }">
    <div class="flex h-dvh bg-muted text-default">
      <nav aria-label="Menu utama" class="flex w-18 shrink-0 flex-col items-center gap-1 border-r border-default bg-elevated py-3">
        <a
          v-for="item in views"
          :key="item.key"
          :href="`#${item.key}`"
          :aria-current="view.key === item.key ? 'page' : undefined"
          class="flex w-16 flex-col items-center gap-1 rounded-lg px-1 py-2 text-xs text-muted outline-primary hover:bg-accented focus-visible:outline-2 aria-[current=page]:bg-primary/10 aria-[current=page]:font-medium aria-[current=page]:text-primary"
        >
          <UChip :show="!!badges[item.key]" :text="badges[item.key]" size="3xl" :color="item.key === 'error' ? 'warning' : 'primary'">
            <UIcon :name="item.icon" class="size-6" />
          </UChip>
          {{ item.label }}
        </a>
        <UColorModeButton class="mt-auto" />
      </nav>

      <div class="flex min-w-0 flex-1 flex-col">
        <UAlert v-if="!connected || error" color="error" variant="solid" icon="i-lucide-unplug" title="Terputus dari server Wapit. Mencoba menghubungkan lagi…" class="rounded-none py-2" />
        <UAlert
          v-if="faults?.length"
          color="warning"
          variant="subtle"
          icon="i-lucide-bug"
          title="Simulasi error aktif"
          :description="faultSummary?.join(' — ')"
          orientation="horizontal"
          :actions="[{ label: 'Matikan', color: 'warning', variant: 'outline', onClick: () => void stopFaults() }]"
          class="rounded-none py-2"
          :ui="{ title: 'text-highlighted', description: 'text-default' }"
        />
        <main class="min-h-0 flex-1">
          <component :is="view.component" :devices="devices" :groups="groups" :initial-chat="initialChat" @open-chat="openChat" />
        </main>
      </div>
    </div>
  </UApp>
</template>
