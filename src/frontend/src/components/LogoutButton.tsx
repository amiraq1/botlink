import {
  RevokeSessionsDialog,
  useAdminSessionActions,
} from "@/components/RevokeSessionsDialog";
import { Button } from "@/components/ui/button";
import { LogOut, ShieldOff } from "lucide-react";

export default function LogoutButton() {
  const session = useAdminSessionActions();

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-ocid="auth.logout_button"
          loading={session.loggingOut}
          disabled={session.loggingOut || session.revoking}
          className="shrink-0 rounded-full bg-secondary transition-smooth"
          onClick={() => void session.handleLogout()}
        >
          <LogOut aria-hidden="true" />
          تسجيل الخروج
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-ocid="auth.revoke_all_button"
          disabled={session.loggingOut || session.revoking}
          className="shrink-0 rounded-full bg-secondary transition-smooth"
          onClick={session.openRevokeDialog}
        >
          <ShieldOff aria-hidden="true" />
          إبطال كل الجلسات
        </Button>
      </div>
      <RevokeSessionsDialog
        open={session.confirmOpen}
        onOpenChange={(open) => {
          if (!session.revoking) {
            session.setConfirmOpen(open);
            if (!open) session.setRevokeError(null);
          }
        }}
        pending={session.revoking}
        error={session.revokeError}
        onConfirm={(e) => void session.handleConfirmRevokeAll(e)}
      />
    </>
  );
}
