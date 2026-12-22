<script setup lang="ts">
import { useAction, useConfirm } from '../actions';
import { api, type Device } from '../api';
import PageView from '../components/PageView.vue';
import { formatChat, formatFull } from '../format';

defineProps<{ devices?: Device[] }>();

const run = useAction();
const confirm = useConfirm();
const path = (device: Device, action = '') => `/devices/${encodeURIComponent(device.id)}${action}`;

const scanning = ref<Device>();
const open = ref(false);
const phone = ref('');
function scan(device: Device) {
  scanning.value = device;
  phone.value = device.suggested_phone;
  open.value = true;
}
async function pair() {
  if (await run(() => api('POST', path(scanning.value!, '/pair'), { phone: phone.value }), 'Nomor terpasang.')) open.value = false;
}

const logout = (device: Device) => run(() => api('POST', path(device, '/logout')), 'Nomor diputus.');
async function remove(device: Device) {
  const sure = await confirm({ title: 'Hapus device?', description: `Device ${device.id} dan semua percakapannya akan dihapus dari Wapit.`, action: 'Hapus' });
  if (sure) await run(() => api('DELETE', path(device)), 'Device dihapus.');
}
</script>

<template>
  <PageView title="Device" description="Device dibuat oleh aplikasi saat menghubungkan nomor. Simulasikan scan untuk menggantikan HP yang memindai QR.">
    <UEmpty v-if="devices && !devices.length" icon="i-lucide-smartphone" title="Belum ada device" description="Klik Hubungkan di aplikasi. Device-nya akan langsung muncul di sini." />
    <ul v-else class="divide-y divide-default rounded-lg border border-default">
      <li v-for="device in devices" :key="device.id" class="flex flex-wrap items-center gap-x-4 gap-y-3 p-4">
        <div class="min-w-0 flex-1 basis-64">
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="font-medium break-all text-highlighted">{{ device.id }}</h2>
            <UBadge :color="device.phone ? 'success' : 'warning'" variant="subtle" :label="device.phone ? 'Terhubung' : 'Menunggu scan'" />
          </div>
          <p class="mt-1 text-sm text-muted">{{ device.phone ? formatChat(device.phone) : `Dibuat ${formatFull(device.created_at)}` }}</p>
          <p class="text-xs break-all text-dimmed">{{ device.webhook_url ? `Webhook: ${device.webhook_url}` : 'Tanpa webhook' }}</p>
        </div>
        <div class="flex gap-2">
          <UButton v-if="!device.phone" label="Simulasikan scan" icon="i-lucide-scan-qr-code" @click="scan(device)" />
          <UButton v-else label="Putuskan" icon="i-lucide-unlink" color="neutral" variant="outline" @click="logout(device)" />
          <UButton icon="i-lucide-trash-2" color="neutral" variant="ghost" aria-label="Hapus device" @click="remove(device)" />
        </div>
      </li>
    </ul>

    <UModal v-model:open="open" title="Simulasikan scan" :description="`Pasang nomor ke device ${scanning?.id}.`" :ui="{ footer: 'justify-end' }">
      <template #body>
        <form id="pair" @submit.prevent="pair">
          <UFormField label="Nomor pengirim" help="Nomor karangan boleh dipakai: tidak ada yang terkirim ke WhatsApp.">
            <UInput v-model="phone" type="tel" autofocus class="w-full" />
          </UFormField>
        </form>
      </template>
      <template #footer>
        <UButton label="Batal" color="neutral" variant="outline" @click="open = false" />
        <UButton type="submit" form="pair" label="Pasang nomor" />
      </template>
    </UModal>
  </PageView>
</template>
