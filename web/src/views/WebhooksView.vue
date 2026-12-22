<script setup lang="ts">
import { useAction } from '../actions';
import { api, type Delivery, type Device } from '../api';
import JsonBlock from '../components/JsonBlock.vue';
import PageView from '../components/PageView.vue';
import { formatFull } from '../format';
import { useLive } from '../live';

defineProps<{ devices?: Device[] }>();
const { data: deliveries, error } = useLive<Delivery[]>(['deliveries'], () => api('GET', '/deliveries'));

const statuses = {
  pending: { label: 'Dikirim', color: 'info' },
  success: { label: 'Berhasil', color: 'success' },
  failed: { label: 'Gagal', color: 'error' },
} as const;

const opened = ref('');
const run = useAction();
const resend = (delivery: Delivery) => run(() => api('POST', `/deliveries/${delivery.id}/resend`));
const clear = () => run(() => api('DELETE', '/deliveries'));
</script>

<template>
  <PageView title="Webhook" description="Kejadian yang dikirim Wapit ke aplikasi: balasan pelanggan, status pesan, dan status device.">
    <template v-if="deliveries?.length" #actions>
      <UButton label="Bersihkan" icon="i-lucide-trash-2" color="neutral" variant="outline" @click="clear" />
    </template>
    <UAlert v-if="error" color="error" variant="subtle" :title="error" />
    <UEmpty
      v-else-if="deliveries && !deliveries.length"
      icon="i-lucide-webhook"
      title="Belum ada webhook"
      description="Atur WHATSAPP_WEBHOOK saat menjalankan Wapit, atau webhook_url per device lewat API. Balas pesan untuk mengirim yang pertama."
    />
    <ul v-else class="divide-y divide-default rounded-lg border border-default">
      <li v-for="delivery in deliveries" :key="delivery.id">
        <div class="flex items-center gap-2 p-3">
          <button type="button" class="flex min-w-0 flex-1 items-center gap-3 rounded text-left outline-primary focus-visible:outline-2" :aria-expanded="opened === delivery.id" @click="opened = opened === delivery.id ? '' : delivery.id">
            <UIcon name="i-lucide-chevron-right" class="size-4 shrink-0 text-muted transition-transform" :class="{ 'rotate-90': opened === delivery.id }" />
            <span class="min-w-0 flex-1">
              <span class="flex flex-wrap items-center gap-2 text-sm font-medium">
                {{ delivery.event }}
                <UBadge v-bind="statuses[delivery.status]" variant="subtle" size="sm" />
                <span v-if="delivery.attempts > 1" class="text-xs font-normal text-muted">{{ delivery.attempts }} percobaan</span>
              </span>
              <span class="block truncate text-xs text-muted">{{ delivery.url }}</span>
              <span v-if="delivery.error" class="block truncate text-xs text-error">{{ delivery.error }}</span>
            </span>
            <time :datetime="delivery.created_at" class="hidden shrink-0 text-xs text-muted sm:block">{{ formatFull(delivery.created_at) }}</time>
          </button>
          <UTooltip text="Kirim ulang">
            <UButton icon="i-lucide-rotate-cw" color="neutral" variant="ghost" aria-label="Kirim ulang" :disabled="delivery.status === 'pending'" @click="resend(delivery)" />
          </UTooltip>
        </div>
        <div v-if="opened === delivery.id" class="px-3 pb-3"><JsonBlock title="Payload" :value="delivery.body" /></div>
      </li>
    </ul>
  </PageView>
</template>
