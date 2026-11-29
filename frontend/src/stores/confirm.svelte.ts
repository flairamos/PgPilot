// 全局删除/破坏性操作确认。确认后由调用方立即执行，界面不提供撤销入口。
export interface ConfirmRequest {
  title: string;
  body: string;
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
  resolve: (ok: boolean) => void;
}

export const confirmStore = $state<{ req: ConfirmRequest | null }>({ req: null });

// confirmAction 打开应用内确认框；已有确认框时先取消旧的，避免堆叠。
export function confirmAction(opts: {
  title: string;
  body: string;
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
}): Promise<boolean> {
  confirmStore.req?.resolve(false);
  return new Promise<boolean>((resolve) => {
    confirmStore.req = { ...opts, resolve };
  });
}

export function settleConfirm(ok: boolean): void {
  const req = confirmStore.req;
  if (!req) return;
  confirmStore.req = null;
  req.resolve(ok);
}
