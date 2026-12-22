<script setup lang="ts">
import { useAction } from '../actions';
import { api, faultLabels, type Device, type Fault, type FaultKind } from '../api';
import PageView from '../components/PageView.vue';
import { useLive } from '../live';

const props = defineProps<{ devices?: Device[] }>();
const { data: faults } = useLive<Fault[]>(['faults'], () => api('GET', '/faults'));

const descriptions: Record<FaultKind, string> = {
  server_error: 'goWA menjawab 500. Aplikasi seharusnya mencoba lagi.',
  unauthorized: 'goWA menolak username atau password.',
  logged_out: 'Nomor dilepas dari HP. Device harus di-scan ulang setelah ini.',
  timeout: 'goWA tidak pernah menjawab sampai aplikasi menyerah.',
  slow: 'Pesan tetap terkirim, tetapi jawabannya terlambat.',
};
const kinds = (Object.keys(faultLabels) as FaultKind[]).map((value) => ({ value, label: faultLabels[value], description: descriptions[value] }));

const ALL = '*';
const form = reactive({ kind: 'server_error' as FaultKind, device: ALL, lasting: 'count', count: 1, delay: 5 });
const deviceItems = computed(() => [{ label: 'Semua device', value: ALL }, ...(props.devices ?? []).map(({ id }) => ({ label: id, value: id }))]);
const lastingItems = [
  { label: 'Beberapa pengiriman', value: 'count' },
  { label: 'Sampai dimatikan', value: 'always' },
];

const run = useAction();
const add = () =>
  run(
    () =>
      api('POST', '/faults', {
        kind: form.kind,
        device_id: form.device === ALL ? '' : form.device,
        delay_seconds: form.kind === 'slow' ? form.delay : 0,
        remaining: form.lasting === 'count' ? form.count : null,
      }),
    'Simulasi error diaktifkan.',
  );
const stop = (fault: Fault) => run(() => api('DELETE', `/faults/${fault.id}`));
</script>

<template>
  <PageView title="Simulasi error" description="Buat pengiriman berikutnya gagal untuk menguji percobaan ulang dan status gagal di aplikasi.">
    <section v-if="faults?.length" class="mb-8">
      <h2 class="mb-2 font-medium text-highlighted">Sedang aktif</h2>
      <ul class="divide-y divide-default rounded-lg border border-default">
        <li v-for="(fault, index) in faults" :key="fault.id" class="flex items-center gap-3 p-3 text-sm">
          <div class="min-w-0 flex-1">
            <p class="font-medium">{{ faultLabels[fault.kind] }}{{ fault.kind === 'slow' ? ` ${fault.delay_seconds} detik` : '' }}</p>
            <p class="text-muted">
              {{ fault.device_id || 'Semua device' }}, {{ fault.remaining === null ? 'sampai dimatikan' : `${fault.remaining} pengiriman lagi` }}{{ index ? ', setelah yang di atas selesai' : '' }}
            </p>
          </div>
          <UButton label="Matikan" size="sm" color="neutral" variant="outline" @click="stop(fault)" />
        </li>
      </ul>
    </section>

    <form class="space-y-6" @submit.prevent="add">
      <URadioGroup v-model="form.kind" legend="Jenis error" :items="kinds" variant="table" />
      <div class="grid gap-4 sm:grid-cols-2">
        <UFormField v-if="form.kind === 'slow'" label="Jeda (detik)" help="1–120 detik."><UInputNumber v-model="form.delay" :min="1" :max="120" class="w-full" /></UFormField>
        <UFormField label="Berlaku untuk"><USelect v-model="form.device" :items="deviceItems" class="w-full" /></UFormField>
        <UFormField label="Lamanya"><USelect v-model="form.lasting" :items="lastingItems" class="w-full" /></UFormField>
        <UFormField v-if="form.lasting === 'count'" label="Jumlah pengiriman"><UInputNumber v-model="form.count" :min="1" :max="1000" class="w-full" /></UFormField>
      </div>
      <UButton type="submit" label="Aktifkan" icon="i-lucide-bug-play" />
    </form>
  </PageView>
</template>
