export type Topic = 'devices' | 'messages' | 'faults' | 'requests' | 'deliveries';

export interface Device {
  id: string;
  phone: string;
  webhook_url: string;
  suggested_phone: string;
  created_at: string;
}

export interface Media {
  file?: string;
  url?: string;
  name?: string;
  mime?: string;
  size?: number;
}

export type Receipt = 'sent' | 'delivered' | 'read';

export interface Message {
  seq: number;
  id: string;
  device_id: string;
  chat: string;
  direction: 'in' | 'out';
  type: 'text' | 'image' | 'document' | 'video' | 'audio' | 'sticker' | 'link' | 'location' | 'contact';
  body: string;
  media: Media | null;
  reply_to: string;
  status: Receipt;
  request: unknown;
  headers: Record<string, string> | null;
  created_at: string;
}

export interface Chat {
  device_id: string;
  chat: string;
  count: number;
  unseen: number;
  last: Message;
}

export type FaultKind = 'unauthorized' | 'server_error' | 'logged_out' | 'timeout' | 'slow';

export interface Fault {
  id: number;
  device_id: string;
  kind: FaultKind;
  delay_seconds: number;
  remaining: number | null;
}

export interface LoggedRequest {
  id: number;
  method: string;
  path: string;
  device_id: string;
  status: number;
  code: string;
  message: string;
  fault: FaultKind | '';
  body: string;
  duration_ms: number;
  created_at: string;
}

export interface Delivery {
  id: string;
  device_id: string;
  event: string;
  url: string;
  body: string;
  status: 'pending' | 'success' | 'failed';
  attempts: number;
  response_status: number;
  error: string;
  created_at: string;
}

export const faultLabels: Record<FaultKind, string> = {
  server_error: 'Error server (500)',
  unauthorized: 'Kredensial ditolak (401)',
  logged_out: 'Nomor ter-logout (409)',
  timeout: 'Tidak menjawab (timeout)',
  slow: 'Lambat',
};

export async function api<T = null>(method: string, path: string, body?: object): Promise<T> {
  const upload = body instanceof FormData;
  let response: Response;
  try {
    response = await fetch(`/wapit/api${path}`, {
      method,
      headers: body && !upload ? { 'Content-Type': 'application/json' } : {},
      body: upload ? body : body && JSON.stringify(body),
    });
  } catch {
    throw new Error('Server Wapit tidak bisa dihubungi.');
  }
  const result = await response.json().catch(() => null);
  if (!response.ok) {
    throw new Error(result?.message ?? `Server menjawab ${response.status}.`);
  }

  return result as T;
}

export function query(params: Record<string, string>) {
  return `?${new URLSearchParams(params)}`;
}
