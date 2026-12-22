import { onScopeDispose, ref, shallowRef, watch, type WatchSource } from 'vue';
import type { Topic } from './api';

type Listener = (topic: Topic | 'all') => void;

const listeners = new Set<Listener>();
export const connected = ref(true);

const source = new EventSource('/wapit/api/events');
source.onmessage = (event) => listeners.forEach((listener) => listener(event.data as Topic));
source.onerror = () => (connected.value = false);
source.onopen = () => {
  // Changes were missed while the connection was down.
  if (!connected.value) listeners.forEach((listener) => listener('all'));
  connected.value = true;
};

/** Loads data now, and again whenever one of the topics or sources changes. */
export function useLive<T>(topics: Topic[], load: () => Promise<T>, sources: WatchSource[] = []) {
  const data = shallowRef<T>();
  const error = ref('');
  let latest = 0;

  async function refresh() {
    const current = ++latest;
    try {
      const result = await load();
      // A slower, older answer must not replace a newer one.
      if (current === latest) {
        data.value = result;
        error.value = '';
      }
    } catch (problem) {
      if (current === latest) error.value = (problem as Error).message;
    }
  }

  const listener: Listener = (topic) => {
    if (topic === 'all' || topics.includes(topic)) void refresh();
  };
  listeners.add(listener);
  onScopeDispose(() => listeners.delete(listener));
  if (sources.length) watch(sources, refresh);
  void refresh();

  return { data, error, refresh };
}
