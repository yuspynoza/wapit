<script setup lang="ts">
import { useAction, useConfirm } from '../actions';
import { api, type Device, type Group, type GroupParticipant } from '../api';
import PageView from '../components/PageView.vue';
import { formatChat, formatFull } from '../format';

const props = defineProps<{ devices?: Device[]; groups?: Group[] }>();
const emit = defineEmits<{ 'open-chat': [target: { device_id: string; chat: string }] }>();

const ALL = '*';
const deviceFilter = ref(ALL);
const deviceItems = computed(() => [{ label: 'Semua device', value: ALL }, ...(props.devices ?? []).map(({ id }) => ({ label: id, value: id }))]);
const pairedDevices = computed(() => (props.devices ?? []).filter(({ phone }) => phone));
const pairedIds = computed(() => pairedDevices.value.map(({ id }) => id));

watch(
  () => props.devices,
  (devices) => {
    if (devices && deviceFilter.value !== ALL && !devices.some(({ id }) => id === deviceFilter.value)) deviceFilter.value = ALL;
  },
);

const visibleGroups = computed(() =>
  (props.groups ?? []).filter((g) => deviceFilter.value === ALL || g.device_id === deviceFilter.value),
);

const run = useAction();
const confirm = useConfirm();
const toast = useToast();

async function copy(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast.add({ title: `${label} disalin.`, color: 'success', icon: 'i-lucide-copy-check' });
  } catch {
    toast.add({ title: `Gagal menyalin ${label.toLowerCase()}.`, color: 'error', icon: 'i-lucide-circle-alert' });
  }
}

const groupPath = (g: Group, suffix = '') => `/groups/${encodeURIComponent(g.device_id)}/${encodeURIComponent(g.jid)}${suffix}`;

const deviceJID = (deviceId: string) => {
  const phone = props.devices?.find(({ id }) => id === deviceId)?.phone;

  return phone ? `${phone}@s.whatsapp.net` : '';
};

// --- Create Group Modal ---
const creating = ref(false);
const createForm = reactive({
  device_id: '',
  name: '',
  topic: '',
  participants: [{ phone: '', display_name: '' }] as { phone: string; display_name: string }[],
});

function openCreate() {
  createForm.device_id =
    deviceFilter.value !== ALL && pairedIds.value.includes(deviceFilter.value) ? deviceFilter.value : (pairedIds.value[0] ?? '');
  createForm.name = '';
  createForm.topic = '';
  createForm.participants = [{ phone: '', display_name: '' }];
  creating.value = true;
}

function addParticipantRow() {
  createForm.participants.push({ phone: '', display_name: '' });
}

function removeParticipantRow(index: number) {
  createForm.participants.splice(index, 1);
}

async function submitCreate() {
  const participants = createForm.participants
    .map((p) => ({ phone: p.phone.trim(), display_name: p.display_name.trim() }))
    .filter((p) => p.phone !== '');
  const ok = await run(
    () =>
      api('POST', '/groups', {
        device_id: createForm.device_id,
        name: createForm.name,
        topic: createForm.topic,
        participants,
      }),
    'Grup dibuat.',
  );
  if (ok) creating.value = false;
}

// --- Manage Group Slideover ---
const managingKey = ref<{ device_id: string; jid: string }>();
const managingOpen = ref(false);
const managing = computed(() =>
  managingKey.value ? props.groups?.find((g) => g.device_id === managingKey.value!.device_id && g.jid === managingKey.value!.jid) : undefined,
);

const editForm = reactive({ name: '', topic: '' });
const newMember = reactive({ phone: '', display_name: '', is_admin: false });

function openManage(group: Group) {
  managingKey.value = { device_id: group.device_id, jid: group.jid };
  editForm.name = group.name;
  editForm.topic = group.topic;
  newMember.phone = '';
  newMember.display_name = '';
  newMember.is_admin = false;
  managingOpen.value = true;
}

watch(managing, (group) => {
  if (!group) {
    managingOpen.value = false;
    return;
  }
  editForm.name = group.name;
  editForm.topic = group.topic;
});

async function saveMeta() {
  if (!managing.value) return;
  await run(() => api('PATCH', groupPath(managing.value!), { name: editForm.name, topic: editForm.topic }), 'Info grup diperbarui.');
}

async function resetInvite() {
  if (!managing.value) return;
  await run(() => api('POST', groupPath(managing.value!, '/invite-link')), 'Link undangan diperbarui.');
}

async function addMember() {
  if (!managing.value || !newMember.phone.trim()) return;
  const ok = await run(
    () =>
      api('POST', groupPath(managing.value!, '/participants'), {
        phone: newMember.phone,
        display_name: newMember.display_name,
        is_admin: newMember.is_admin,
      }),
    'Anggota ditambahkan.',
  );
  if (ok) {
    newMember.phone = '';
    newMember.display_name = '';
    newMember.is_admin = false;
  }
}

async function toggleAdmin(member: GroupParticipant) {
  if (!managing.value) return;
  const next = !member.is_admin;
  await run(
    () => api('PATCH', groupPath(managing.value!, `/participants/${encodeURIComponent(member.jid)}`), { is_admin: next }),
    next ? 'Anggota dijadikan admin.' : 'Hak admin dicabut.',
  );
}

async function kickMember(member: GroupParticipant) {
  if (!managing.value) return;
  const label = member.display_name ? `${member.display_name} (${formatChat(member.jid)})` : formatChat(member.jid);
  const sure = await confirm({
    title: 'Keluarkan anggota?',
    description: `${label} akan dikeluarkan dari grup ${managing.value.name}.`,
    action: 'Keluarkan',
  });
  if (sure) {
    await run(
      () => api('DELETE', groupPath(managing.value!, `/participants/${encodeURIComponent(member.jid)}`)),
      'Anggota dikeluarkan.',
    );
  }
}

async function removeGroup(group: Group) {
  const sure = await confirm({
    title: 'Keluar & hapus grup?',
    description: `Grup ${group.name} akan dihapus dari daftar grup device ${group.device_id}. Histori pesan tetap tersimpan di halaman Pesan.`,
    action: 'Hapus grup',
  });
  if (sure) {
    if (await run(() => api('DELETE', groupPath(group)), 'Grup dihapus.')) {
      if (managingKey.value?.jid === group.jid && managingKey.value?.device_id === group.device_id) managingOpen.value = false;
    }
  }
}
</script>

<template>
  <PageView
    title="Grup"
    description="Buat dan kelola grup WhatsApp simulasi untuk menguji API grup goWA, percakapan grup, dan webhook group.participants."
  >
    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <USelect v-if="(devices?.length ?? 0) > 1" v-model="deviceFilter" :items="deviceItems" icon="i-lucide-smartphone" aria-label="Filter device" class="w-48" />
        <UTooltip :text="pairedIds.length ? 'Buat grup simulasi baru' : 'Pasang minimal satu device dulu di halaman Device'">
          <UButton label="Buat grup" icon="i-lucide-plus" :disabled="!pairedIds.length" @click="openCreate" />
        </UTooltip>
      </div>
    </template>

    <UEmpty
      v-if="groups && !visibleGroups.length"
      icon="i-lucide-users"
      title="Belum ada grup"
      :description="
        pairedIds.length
          ? 'Buat grup dari tombol di atas atau lewat endpoint POST /group dari aplikasi Anda.'
          : 'Hubungkan device terlebih dahulu di halaman Device, lalu buat grup di sini.'
      "
    />

    <ul v-else class="divide-y divide-default rounded-lg border border-default">
      <li v-for="group in visibleGroups" :key="`${group.device_id}/${group.jid}`" class="flex flex-wrap items-start gap-x-4 gap-y-3 p-4">
        <div class="min-w-0 flex-1 basis-64">
          <div class="flex flex-wrap items-center gap-2">
            <UIcon name="i-lucide-users" class="size-4 shrink-0 text-primary" />
            <h2 class="font-medium break-all text-highlighted">{{ group.name }}</h2>
            <UBadge color="neutral" variant="subtle" :label="`${group.participants.length} anggota`" />
            <UBadge v-if="deviceFilter === ALL && (devices?.length ?? 0) > 1" color="primary" variant="soft" :label="group.device_id" />
          </div>
          <p v-if="group.topic" class="mt-1 text-sm text-default">{{ group.topic }}</p>
          <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
            <button
              type="button"
              class="inline-flex items-center gap-1 font-mono hover:text-highlighted"
              title="Salin JID grup"
              @click="copy(group.jid, 'JID grup')"
            >
              <span>{{ group.jid }}</span>
              <UIcon name="i-lucide-copy" class="size-3" />
            </button>
            <span>Dibuat {{ formatFull(group.created_at) }}</span>
          </div>
        </div>

        <div class="flex flex-wrap gap-2">
          <UButton
            label="Buka percakapan"
            icon="i-lucide-messages-square"
            size="sm"
            @click="emit('open-chat', { device_id: group.device_id, chat: group.jid })"
          />
          <UButton label="Kelola" icon="i-lucide-settings-2" size="sm" color="neutral" variant="outline" @click="openManage(group)" />
          <UButton icon="i-lucide-trash-2" size="sm" color="neutral" variant="ghost" aria-label="Hapus grup" @click="removeGroup(group)" />
        </div>
      </li>
    </ul>

    <UModal v-model:open="creating" title="Buat grup baru" description="Device yang dipilih otomatis menjadi pemilik (super admin) grup." :ui="{ footer: 'justify-end' }">
      <template #body>
        <form id="create-group" class="space-y-4" @submit.prevent="submitCreate">
          <UFormField label="Device">
            <USelect v-model="createForm.device_id" :items="pairedIds" class="w-full" />
          </UFormField>
          <UFormField label="Nama grup" required>
            <UInput v-model="createForm.name" placeholder="Tim Operasional" maxlength="100" autofocus class="w-full" />
          </UFormField>
          <UFormField label="Topik / deskripsi" help="Opsional.">
            <UTextarea v-model="createForm.topic" :rows="2" placeholder="Koordinasi harian dan notifikasi sistem" class="w-full" />
          </UFormField>
          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <span class="text-sm font-medium text-highlighted">Anggota awal</span>
              <UButton label="Tambah baris" icon="i-lucide-plus" size="xs" color="neutral" variant="ghost" @click="addParticipantRow" />
            </div>
            <div v-for="(row, index) in createForm.participants" :key="index" class="flex gap-2">
              <UInput v-model="row.phone" type="tel" placeholder="6281234567890" aria-label="Nomor anggota" class="flex-1" />
              <UInput v-model="row.display_name" placeholder="Nama (opsional)" aria-label="Nama anggota" class="flex-1" />
              <UButton
                v-if="createForm.participants.length > 1"
                icon="i-lucide-x"
                color="neutral"
                variant="ghost"
                aria-label="Hapus baris"
                @click="removeParticipantRow(index)"
              />
            </div>
            <p class="text-xs text-muted">Format nomor internasional tanpa angka 0 di depan, misalnya 6281234567890.</p>
          </div>
        </form>
      </template>
      <template #footer>
        <UButton label="Batal" color="neutral" variant="outline" @click="creating = false" />
        <UButton type="submit" form="create-group" label="Buat grup" :disabled="!createForm.name.trim() || !createForm.device_id" />
      </template>
    </UModal>

    <USlideover v-model:open="managingOpen" :title="managing?.name ?? 'Kelola grup'" :description="managing?.jid">
      <template #body>
        <div v-if="managing" class="space-y-6">
          <form class="space-y-3" @submit.prevent="saveMeta">
            <h3 class="text-sm font-medium text-highlighted">Informasi grup</h3>
            <UFormField label="Nama grup">
              <UInput v-model="editForm.name" maxlength="100" class="w-full" />
            </UFormField>
            <UFormField label="Topik / deskripsi">
              <UTextarea v-model="editForm.topic" :rows="2" class="w-full" />
            </UFormField>
            <UButton type="submit" label="Simpan perubahan" size="sm" :disabled="!editForm.name.trim()" />
          </form>

          <div class="space-y-2 border-t border-default pt-4">
            <h3 class="text-sm font-medium text-highlighted">Link undangan</h3>
            <div class="flex items-center gap-2">
              <UInput :model-value="managing.invite_link" readonly class="flex-1 font-mono text-xs" />
              <UButton icon="i-lucide-copy" color="neutral" variant="outline" size="sm" aria-label="Salin link" @click="copy(managing.invite_link, 'Link undangan')" />
              <UTooltip text="Buat ulang link undangan">
                <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="sm" aria-label="Reset link" @click="resetInvite" />
              </UTooltip>
            </div>
          </div>

          <div class="space-y-3 border-t border-default pt-4">
            <div class="flex items-center justify-between">
              <h3 class="text-sm font-medium text-highlighted">Anggota ({{ managing.participants.length }})</h3>
            </div>

            <form class="space-y-2 rounded-lg border border-default bg-elevated/50 p-3" @submit.prevent="addMember">
              <p class="text-xs font-medium text-muted">Tambah anggota (memicu webhook group.participants)</p>
              <div class="grid gap-2 sm:grid-cols-2">
                <UInput v-model="newMember.phone" type="tel" size="sm" placeholder="6281234567890" />
                <UInput v-model="newMember.display_name" size="sm" placeholder="Nama (opsional)" />
              </div>
              <div class="flex items-center justify-between">
                <UCheckbox v-model="newMember.is_admin" label="Jadikan admin" />
                <UButton type="submit" label="Tambah" icon="i-lucide-user-plus" size="xs" :disabled="!newMember.phone.trim()" />
              </div>
            </form>

            <ul class="divide-y divide-default rounded-lg border border-default">
              <li v-for="member in managing.participants" :key="member.jid" class="flex items-center gap-2 p-2.5 text-sm">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="truncate font-medium text-highlighted">{{ member.display_name || formatChat(member.jid) }}</span>
                    <UBadge v-if="member.is_super_admin" color="primary" variant="subtle" size="xs" label="Pemilik" />
                    <UBadge v-else-if="member.is_admin" color="info" variant="subtle" size="xs" label="Admin" />
                    <UBadge v-if="member.jid === deviceJID(managing.device_id)" color="neutral" variant="outline" size="xs" label="Device ini" />
                  </div>
                  <p v-if="member.display_name" class="truncate text-xs text-muted">{{ formatChat(member.jid) }}</p>
                </div>
                <div v-if="member.jid !== deviceJID(managing.device_id)" class="flex shrink-0 gap-1">
                  <UTooltip :text="member.is_admin ? 'Cabut admin' : 'Jadikan admin'">
                    <UButton
                      :icon="member.is_admin ? 'i-lucide-shield-off' : 'i-lucide-shield'"
                      size="xs"
                      color="neutral"
                      variant="ghost"
                      :aria-label="member.is_admin ? 'Cabut admin' : 'Jadikan admin'"
                      @click="toggleAdmin(member)"
                    />
                  </UTooltip>
                  <UTooltip text="Keluarkan dari grup">
                    <UButton icon="i-lucide-user-minus" size="xs" color="error" variant="ghost" aria-label="Keluarkan" @click="kickMember(member)" />
                  </UTooltip>
                </div>
              </li>
            </ul>
          </div>
        </div>
      </template>
    </USlideover>
  </PageView>
</template>
