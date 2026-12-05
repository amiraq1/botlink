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
import { Button } from "@/components/ui/button";
import { authKey, useRevokeAllSessions } from "@/hooks/useAdminQueries";
import { ApiError, logout } from "@/lib/api";
import { useQueryClient } from "@tanstack/react-query";
import { LogOut, ShieldOff } from "lucide-react";
import { useRef, useState } from "react";

export default function LogoutButton() {
  const queryClient = useQueryClient();
  const revokeAll = useRevokeAllSessions();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [revokeError, setRevokeError] = useState<string | null>(null);
  const loggingOutRef = useRef(false);
  const revokingRef = useRef(false);

  const handleLogout = async () => {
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
  };

  const handleConfirmRevokeAll = async (event: React.MouseEvent) => {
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
  };

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-ocid="auth.logout_button"
          loading={loggingOut}
          disabled={loggingOut || revokeAll.isPending}
          className="shrink-0 rounded-full bg-secondary transition-smooth"
          onClick={() => void handleLogout()}
        >
          <LogOut aria-hidden="true" />
          تسجيل الخروج
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-ocid="auth.revoke_all_button"
          disabled={loggingOut || revokeAll.isPending}
          className="shrink-0 rounded-full bg-secondary transition-smooth"
          onClick={() => {
            setRevokeError(null);
            setConfirmOpen(true);
          }}
        >
          <ShieldOff aria-hidden="true" />
          إبطال كل الجلسات
        </Button>
      </div>
      <AlertDialog
        open={confirmOpen}
        onOpenChange={(open) => {
          if (!revokeAll.isPending) {
            setConfirmOpen(open);
            if (!open) setRevokeError(null);
          }
        }}
      >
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
          {revokeError ? (
            <p
              role="alert"
              data-ocid="auth.revoke_error_state"
              className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs font-medium text-destructive"
            >
              {revokeError}
            </p>
          ) : null}
          <AlertDialogFooter className="flex-row-reverse justify-start gap-2 sm:justify-start">
            <AlertDialogAction
              data-ocid="auth.revoke_confirm_button"
              onClick={(e) => void handleConfirmRevokeAll(e)}
              disabled={revokeAll.isPending}
              className="rounded-full bg-destructive font-bold text-background hover:bg-destructive/90"
            >
              {revokeAll.isPending ? "جارٍ الإبطال…" : "تأكيد إبطال كل الجلسات"}
            </AlertDialogAction>
            <AlertDialogCancel
              data-ocid="auth.revoke_cancel_button"
              disabled={revokeAll.isPending}
              className="rounded-full border-border bg-secondary text-secondary-foreground hover:bg-accent"
            >
              إلغاء
            </AlertDialogCancel>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
