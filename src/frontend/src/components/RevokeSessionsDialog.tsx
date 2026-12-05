import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { authKey, useRevokeAllSessions } from "@/hooks/useAdminQueries";
import { ApiError, logout } from "@/lib/api";
import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";

/** Shared admin logout + revoke-all sessions state used by header and chat menu. */
export function useAdminSessionActions() {
  const queryClient = useQueryClient();
  const revokeAll = useRevokeAllSessions();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [revokeError, setRevokeError] = useState<string | null>(null);
  const loggingOutRef = useRef(false);
  const revokingRef = useRef(false);

  const handleLogout = useCallback(async () => {
    if (loggingOutRef.current) return;
    loggingOutRef.current = true;
    setLoggingOut(true);
    try {
      await logout();
    } catch {
      // Even if the request fails, drop the local session state.
    }
    queryClient.clear();
    await queryClient.invalidateQueries({ queryKey: authKey });
    window.location.assign("/admin");
  }, [queryClient]);

  const openRevokeDialog = useCallback(() => {
    setRevokeError(null);
    setConfirmOpen(true);
  }, []);

  const handleConfirmRevokeAll = useCallback(
    async (event: React.MouseEvent) => {
      event.preventDefault();
      if (revokingRef.current || revokeAll.isPending) return;
      revokingRef.current = true;
      setRevokeError(null);
      try {
        await revokeAll.mutateAsync();
        setConfirmOpen(false);
        await handleLogout();
      } catch (err) {
        if (
          err instanceof ApiError &&
          (err.status === 401 || err.status === 403)
        ) {
          setConfirmOpen(false);
          await handleLogout();
          return;
        }
        setRevokeError(
          "تعذّر إبطال كل الجلسات. تحقق من الاتصال ثم حاول مرة أخرى.",
        );
      } finally {
        revokingRef.current = false;
      }
    },
    [handleLogout, revokeAll],
  );

  return {
    confirmOpen,
    setConfirmOpen,
    loggingOut,
    revoking: revokeAll.isPending,
    revokeError,
    setRevokeError,
    handleLogout,
    openRevokeDialog,
    handleConfirmRevokeAll,
  };
}

export function RevokeSessionsDialog({
  open,
  onOpenChange,
  pending,
  error,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  pending: boolean;
  error: string | null;
  onConfirm: (event: React.MouseEvent) => void;
}) {
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent
        dir="rtl"
        data-ocid="auth.revoke_dialog"
        className="border-border bg-card text-foreground sm:max-w-md"
      >
        <AlertDialogHeader className="text-right sm:text-right">
          <AlertDialogTitle className="font-display text-lg font-bold text-destructive">
            تأكيد إبطال كل الجلسات
          </AlertDialogTitle>
          <AlertDialogDescription className="text-sm leading-relaxed text-muted-foreground">
            سيتم إنهاء جميع جلسات المشرف النشطة على الخادم فورًا، وسيلزم إدخال
            كلمة المرور مجددًا في هذا المتصفح وباقي الأجهزة.
          </AlertDialogDescription>
        </AlertDialogHeader>
        {error ? (
          <p
            role="alert"
            data-ocid="auth.revoke_error_state"
            className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs font-medium text-destructive"
          >
            {error}
          </p>
        ) : null}
        <AlertDialogFooter className="flex-row-reverse justify-start gap-2 sm:justify-start">
          <AlertDialogAction
            data-ocid="auth.revoke_confirm_button"
            onClick={onConfirm}
            disabled={pending}
            className="rounded-full bg-destructive font-bold text-background hover:bg-destructive/90"
          >
            {pending ? "جارٍ الإبطال…" : "تأكيد إبطال كل الجلسات"}
          </AlertDialogAction>
          <AlertDialogCancel
            data-ocid="auth.revoke_cancel_button"
            disabled={pending}
            className="rounded-full border-border bg-secondary text-secondary-foreground hover:bg-accent"
          >
            إلغاء
          </AlertDialogCancel>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
