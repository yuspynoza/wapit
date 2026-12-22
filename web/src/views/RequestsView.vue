<script setup lang="ts">
import { useAction } from '../actions';
import { api, faultLabels, type Device, type LoggedRequest } from '../api';
import JsonBlock from '../components/JsonBlock.vue';
import PageView from '../components/PageView.vue';
import { formatFull } from '../format';
import { useLive } from '../live';

defineProps<{ devices?: Device[] }>();
const { data: requests, error } = useLive<LoggedRequest[]>(['requests'], () => api('GET', '/requests'));

const onlyFailed = ref(false);
const shown = computed(() => requests.value?.filter((request) => !onlyFailed.value || request.status !== 200));
const opened = ref(0);
const run = useAction();
const clear = () => run(() => api('DELETE', '/requests'));
</script>

<template>
  <PageView title="Log request" description="Panggilan aplikasi ke API goWA, termasuk yang gagal. Pembacaan status yang berhasil tidak dicatat.">
    <template v-if="requests?.length" #actions>
      <div class="flex items-center gap-4">
        <USwitch v-model="onlyFailed" label="Hanya yang gagal" />
        <UButton label="Bersihkan" icon="i-lucide-trash-2" color="neutral" variant="outline" @click="clear" />
      </div>
    </template>
    <UAlert v-if="error" color="error" variant="subtle" :title="error" />
    <UEmpty
      v-else-if="shown && !shown.length"
      icon="i-lucide-scroll-text"
      :title="requests?.length ? 'Tidak ada yang gagal' : 'Belum ada request'"
      :description="requests?.length ? 'Semua request yang tercatat berhasil.' : 'Request dari aplikasi akan tercatat di sini.'"
    />
    <ul v-else class="divide-y divide-default rounded-lg border border-default">
      <li v-for="request in shown" :key="request.id">
        <button type="button" class="flex w-full items-center gap-3 p-3 text-left -outline-offset-2 outline-primary focus-visible:outline-2" :aria-expanded="opened === request.id" @click="opened = opened === request.id ? 0 : request.id">
          <UIcon name="i-lucide-chevron-right" class="size-4 shrink-0 text-muted transition-transform" :class="{ 'rotate-90': opened === request.id }" />
          <UBadge :label="request.status ? String(request.status) : 'Timeout'" :color="request.status === 200 ? 'success' : 'error'" variant="subtle" size="sm" />
          <span class="min-w-0 flex-1">
            <span class="block truncate font-mono text-xs">{{ request.method }} {{ request.path }}</span>
            <span v-if="request.status !== 200" class="block truncate text-xs text-muted">{{ request.message || request.code }}</span>
          </span>
          <UBadge v-if="request.fault" label="Simulasi" color="warning" variant="subtle" size="sm" />
          <time :datetime="request.created_at" class="hidden shrink-0 text-xs text-muted sm:block">{{ formatFull(request.created_at) }}</time>
        </button>
        <div v-if="opened === request.id" class="space-y-3 px-3 pb-3 text-sm">
          <p class="text-muted">
            {{ request.device_id || 'Tanpa device' }}, {{ request.duration_ms.toLocaleString('id-ID') }} ms, {{ request.code }}{{ request.fault ? `, simulasi: ${faultLabels[request.fault]}` : '' }}
          </p>
          <JsonBlock v-if="request.body" title="Isi request" :value="request.body" />
        </div>
      </li>
    </ul>
  </PageView>
</template>
