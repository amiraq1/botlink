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
import { useDeleteGroup } from "@/hooks/useAdminQueries";
import type { GroupId } from "@/lib/api";
import { formatNumberAr } from "@/lib/convert";
import {
  DELETE_GROUP_ERROR_MESSAGE,
  type DeleteGroupTarget,
  canConfirmGroupDelete,
} from "@/lib/deleteGroup";
import { Loader2, MessageSquare, Users } from "lucide-react";
import { useEffect, useRef, useState } from "react";

export type { DeleteGroupTarget };

export function DeleteGroupSummaryCard({
  target,
}: {
  target: DeleteGroupTarget;
}) {
  return (
    <div
      data-ocid="group.delete_summary"
      className="rounded-xl border border-border-subtle bg-surface/60 px-3.5 py-2.5 text-xs text-foreground-secondary"
    >
      <p className="truncate font-semibold text-foreground">
        <bdi dir="auto">{target.name}</bdi>
      </p>
      <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground">
        <span className="inline-flex items-center gap-1">
          <Users aria-hidden="true" className="size-3.5" />
          {formatNumberAr(target.memberCount)} أعضاء
        </span>
        <span aria-hidden="true" className="text-border-strong">
          ·
        </span>
        <span className="inline-flex items-center gap-1">
          <MessageSquare aria-hidden="true" className="size-3.5" />
          {formatNumberAr(target.messageCount)} رسالة
        </span>
      </div>
    </div>
  );
}

export function DeleteGroupDialogView({
  target,
  pending,
  error,
  onOpenChange,
  onConfirm,
}: {
  target: DeleteGroupTarget | null;
  pending: boolean;
  error: string | null;
  onOpenChange: (open: boolean) => void;
  onConfirm: (event: React.MouseEvent) => void;
}) {
  return (
    <AlertDialog
      open={target !== null}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !pending) {
          onOpenChange(false);
        }
      }}
    >
      <AlertDialogContent
        dir="rtl"
        data-testid="delete-group-dialog"
        data-ocid="group.delete_dialog"
        className="border-border bg-card text-foreground sm:max-w-md"
      >
        <AlertDialogHeader className="text-start sm:text-start">
          <AlertDialogTitle
            data-testid="delete-group-title"
            className="font-display text-lg font-bold text-destructive"
          >
            حذف المجموعة نهائيًا
          </AlertDialogTitle>
          <AlertDialogDescription
            data-testid="delete-group-description"
            className="text-sm leading-relaxed text-muted-foreground"
          >
            هذا الإجراء نهائي ولا يمكن التراجع عنه. سيتم حذف المجموعة وجميع
            الأعضاء والرسائل وسجل الأدوار التابعة لها بشكل دائم.
          </AlertDialogDescription>
        </AlertDialogHeader>

        {target ? <DeleteGroupSummaryCard target={target} /> : null}

        {error ? (
          <p
            role="alert"
            data-ocid="group.delete_error_state"
            className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs font-medium text-destructive"
          >
            {error}
          </p>
        ) : null}

        <AlertDialogFooter className="flex-row-reverse justify-start gap-2 sm:justify-start">
          <AlertDialogAction
            data-testid="delete-group-confirm-button"
            data-ocid="group.delete_confirm_button"
            onClick={onConfirm}
            disabled={pending}
            aria-busy={pending}
            className="rounded-full bg-destructive font-bold text-background hover:bg-destructive/90"
          >
            {pending ? (
              <>
                <Loader2 aria-hidden="true" className="size-4 animate-spin" />
                جارٍ الحذف…
              </>
            ) : (
              "حذف المجموعة نهائيًا"
            )}
          </AlertDialogAction>
          <AlertDialogCancel
            data-testid="delete-group-cancel-button"
            data-ocid="group.delete_cancel_button"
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

/** Shared permanent group deletion confirmation dialog used by GroupCard and ChatTopBar. */
export function DeleteGroupDialog({
  target,
  onOpenChange,
  onDeleted,
}: {
  target: DeleteGroupTarget | null;
  onOpenChange: (open: boolean) => void;
  onDeleted?: (groupId: GroupId) => void;
}) {
  const deleteGroup = useDeleteGroup();
  const [error, setError] = useState<string | null>(null);
  const deletingRef = useRef(false);
  const targetId = target?.id ?? null;

  useEffect(() => {
    if (targetId !== null) {
      setError(null);
    }
  }, [targetId]);

  const handleConfirm = async (event: React.MouseEvent) => {
    event.preventDefault();
    const t = target;
    if (!t) return;
    if (
      !canConfirmGroupDelete({
        target: t,
        pending: deleteGroup.isPending,
        inFlight: deletingRef.current,
      })
    ) {
      return;
    }
    deletingRef.current = true;
    setError(null);
    try {
      await deleteGroup.mutateAsync(t.id);
      onOpenChange(false);
      onDeleted?.(t.id);
    } catch {
      setError(DELETE_GROUP_ERROR_MESSAGE);
    } finally {
      deletingRef.current = false;
    }
  };

  return (
    <DeleteGroupDialogView
      target={target}
      pending={deleteGroup.isPending}
      error={error}
      onOpenChange={(open) => {
        if (!open) setError(null);
        onOpenChange(open);
      }}
      onConfirm={(e) => void handleConfirm(e)}
    />
  );
}
