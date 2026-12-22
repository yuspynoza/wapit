import type { Message } from './api';

const time = new Intl.DateTimeFormat('id-ID', { hour: '2-digit', minute: '2-digit' });
const day = new Intl.DateTimeFormat('id-ID', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
const shortDay = new Intl.DateTimeFormat('id-ID', { day: 'numeric', month: 'short' });
const full = new Intl.DateTimeFormat('id-ID', { dateStyle: 'medium', timeStyle: 'medium' });

export const formatTime = (value: string) => time.format(new Date(value));
export const formatFull = (value: string) => full.format(new Date(value));

export function formatDay(value: string) {
  const date = new Date(value);
  const today = new Date();
  if (date.toDateString() === today.toDateString()) return 'Hari ini';
  today.setDate(today.getDate() - 1);

  return date.toDateString() === today.toDateString() ? 'Kemarin' : day.format(date);
}

export function formatWhen(value: string) {
  const date = new Date(value);

  return date.toDateString() === new Date().toDateString() ? time.format(date) : shortDay.format(date);
}

/** Turns "6281234567890@s.whatsapp.net" into "+62 812-3456-7890". Other kinds of chats keep their id. */
export function formatChat(jid: string) {
  const [number = '', server] = jid.split('@');
  if (server && server !== 's.whatsapp.net') return jid;
  const local = /^62(\d{3})(\d{3,4})(\d+)$/.exec(number);

  return local ? `+62 ${local[1]}-${local[2]}-${local[3]}` : `+${number}`;
}

export function formatSize(bytes = 0) {
  const [value, unit] = bytes < 1e3 ? [bytes, 'B'] : bytes < 1e6 ? [bytes / 1e3, 'KB'] : [bytes / 1e6, 'MB'];

  return `${value.toLocaleString('id-ID', { maximumFractionDigits: 1 })} ${unit}`;
}

export function prettyJSON(value: unknown) {
  try {
    return JSON.stringify(typeof value === 'string' ? JSON.parse(value) : value, null, 2);
  } catch {
    return String(value);
  }
}

const labels: Partial<Record<Message['type'], string>> = {
  image: 'Gambar',
  document: 'Dokumen',
  video: 'Video',
  audio: 'Audio',
  sticker: 'Stiker',
  location: 'Lokasi',
  contact: 'Kontak',
};

export function summarize(message: Message) {
  const text = message.body.replaceAll('\n', ' ');
  const label = labels[message.type];

  return label ? [label, text].filter(Boolean).join(': ') : text;
}
