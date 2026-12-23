import ConfirmModal from './components/ConfirmModal.vue';

/** Runs a change and shows the reason when it fails. It resolves to whether the change worked. */
export function useAction() {
  const toast = useToast();

  return async (change: () => Promise<unknown>, success?: string) => {
    try {
      await change();
      if (success) toast.add({ title: success, color: 'success', icon: 'i-lucide-check' });

      return true;
    } catch (problem) {
      toast.add({ title: (problem as Error).message, color: 'error', icon: 'i-lucide-circle-alert' });

      return false;
    }
  };
}

export function useConfirm() {
  const overlay = useOverlay();

  return async (props: { title: string; description: string; action: string }) => {
    const modal = overlay.create(ConfirmModal, { destroyOnClose: true, props });

    return Boolean(await modal.open().result);
  };
}
