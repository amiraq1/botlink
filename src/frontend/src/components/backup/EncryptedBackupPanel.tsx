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
import {
  type BackupRestoreSummary,
  exportEncryptedBackup,
  restoreEncryptedBackup,
} from "@/lib/api";
import { formatNumberAr } from "@/lib/convert";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  CheckCircle2,
  Download,
  KeyRound,
  ShieldCheck,
  Upload,
} from "lucide-react";
import { type FormEvent, useRef, useState } from "react";

const MIN_PASSPHRASE_CHARS = 12;

export default function EncryptedBackupPanel() {
  const queryClient = useQueryClient();

  const [exportPassphrase, setExportPassphrase] = useState("");
  const [exportBusy, setExportBusy] = useState(false);
  const [exportError, setExportError] = useState("");
  const [exportSuccess, setExportSuccess] = useState(false);

  const [restoreFile, setRestoreFile] = useState<File | null>(null);
  const [restorePassphrase, setRestorePassphrase] = useState("");
  const [restoreBusy, setRestoreBusy] = useState(false);
  const [restoreError, setRestoreError] = useState("");
  const [restoreResult, setRestoreResult] =
    useState<BackupRestoreSummary | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const exportLen = Array.from(exportPassphrase).length;
  const exportValid =
    exportLen >= MIN_PASSPHRASE_CHARS && exportPassphrase.trim().length > 0;

  const restoreLen = Array.from(restorePassphrase).length;
  const restoreValid =
    restoreFile !== null &&
    restoreLen >= MIN_PASSPHRASE_CHARS &&
    restorePassphrase.trim().length > 0;

  const handleExport = async (e: FormEvent) => {
    e.preventDefault();
    if (!exportValid || exportBusy) return;
    setExportError("");
    setExportSuccess(false);
    setExportBusy(true);
    try {
      const blob = await exportEncryptedBackup(exportPassphrase);
      setExportPassphrase("");
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = "botlink-backup.botlink";
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      setExportSuccess(true);
    } catch (err) {
      setExportError(
        err instanceof Error ? err.message : "تعذر تصدير النسخة الاحتياطية.",
      );
    } finally {
      setExportBusy(false);
    }
  };

  const handleRestoreRequest = (e: FormEvent) => {
    e.preventDefault();
    if (!restoreValid || restoreBusy) return;
    setRestoreError("");
    setRestoreResult(null);
    setConfirmOpen(true);
  };

  const handleConfirmRestore = async () => {
    if (!restoreFile || !restoreValid || restoreBusy) return;
    setConfirmOpen(false);
    setRestoreError("");
    setRestoreResult(null);
    setRestoreBusy(true);
    try {
      const summary = await restoreEncryptedBackup(
        restoreFile,
        restorePassphrase,
      );
      setRestorePassphrase("");
      setRestoreFile(null);
      if (fileInputRef.current) {
        fileInputRef.current.value = "";
      }
      setRestoreResult(summary);
      await queryClient.invalidateQueries({ queryKey: ["admin"] });
    } catch (err) {
      setRestoreError(
        err instanceof Error
          ? err.message
          : "تعذر فك تشفير الملف أو استعادة النسخة الاحتياطية.",
      );
    } finally {
      setRestoreBusy(false);
    }
  };

  return (
    <div
      dir="rtl"
      data-ocid="backup.panel"
      className="grid gap-6 lg:grid-cols-2 lg:items-start"
    >
      {/* Export Encrypted Backup Card */}
      <section className="rounded-2xl border border-border bg-card p-5 shadow-xs">
        <div className="mb-3 flex items-center gap-2.5">
          <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-xl bg-primary/15 text-primary">
            <ShieldCheck aria-hidden="true" className="size-5" />
          </span>
          <div className="min-w-0">
            <h2 className="font-display text-base font-bold text-foreground">
              تصدير نسخة احتياطية مشفّرة (.botlink)
            </h2>
            <p className="text-xs text-muted-foreground">
              تشفير AES-256-GCM مع Argon2id يتضمن الغرف والرسائل والتوكنات.
            </p>
          </div>
        </div>

        <form onSubmit={handleExport} className="space-y-3">
          <div>
            <label
              htmlFor="backup-export-passphrase"
              className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-foreground-secondary"
            >
              <KeyRound aria-hidden="true" className="size-3.5" />
              عبارة المرور للتشفير ({formatNumberAr(MIN_PASSPHRASE_CHARS)} حرفاً
              على الأقل)
            </label>
            <input
              id="backup-export-passphrase"
              type="password"
              autoComplete="new-password"
              value={exportPassphrase}
              onChange={(e) => {
                setExportPassphrase(e.target.value);
                setExportSuccess(false);
                setExportError("");
              }}
              placeholder="أدخل عبارة مرور قوية..."
              data-ocid="backup.export_passphrase_input"
              className="admin-input min-h-11 w-full px-3 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
            />
            <p className="mt-1 text-2xs text-muted-foreground tabular">
              {formatNumberAr(exportLen)} /{" "}
              {formatNumberAr(MIN_PASSPHRASE_CHARS)} حد أدنى · لا تُحفظ عبارة
              المرور في المتصفح أو الخادم.
            </p>
          </div>

          <button
            type="submit"
            disabled={!exportValid || exportBusy}
            data-ocid="backup.export_submit_button"
            className="inline-flex min-h-11 w-full items-center justify-center gap-2 rounded-full bg-primary px-5 text-sm font-bold text-primary-foreground transition-opacity hover:opacity-90 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
          >
            <Download aria-hidden="true" className="size-4" />
            {exportBusy
              ? "جارٍ التشفير والتجهيز..."
              : "تصدير نسخة مشفّرة (.botlink)"}
          </button>

          {exportError ? (
            <p
              role="alert"
              data-ocid="backup.export_error_state"
              className="text-xs text-destructive"
            >
              {exportError}
            </p>
          ) : null}
          {exportSuccess ? (
            <output
              data-ocid="backup.export_success_state"
              className="flex items-center gap-1.5 text-xs font-medium text-success"
            >
              <CheckCircle2 aria-hidden="true" className="size-4 shrink-0" />
              تم تصدير النسخة المشفّرة وتنزيلها بنجاح.
            </output>
          ) : null}
        </form>
      </section>

      {/* Restore Encrypted Backup Card */}
      <section className="rounded-2xl border border-border bg-card p-5 shadow-xs">
        <div className="mb-3 flex items-center gap-2.5">
          <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-xl bg-amber-500/15 text-amber-300">
            <AlertTriangle aria-hidden="true" className="size-5" />
          </span>
          <div className="min-w-0">
            <h2 className="font-display text-base font-bold text-foreground">
              استعادة نسخة احتياطية (.botlink)
            </h2>
            <p className="text-xs text-muted-foreground">
              تُعاد تشفير التوكنات تلقائياً بمفتاح الخادم الحالي داخل معاملة ذرية.
            </p>
          </div>
        </div>

        <form onSubmit={handleRestoreRequest} className="space-y-3">
          <div>
            <label
              htmlFor="backup-restore-file"
              className="mb-1.5 block text-xs font-semibold text-foreground-secondary"
            >
              ملف النسخة الاحتياطية (.botlink)
            </label>
            <input
              ref={fileInputRef}
              id="backup-restore-file"
              type="file"
              accept=".botlink,application/octet-stream"
              data-ocid="backup.restore_file_input"
              onChange={(e) => {
                setRestoreFile(e.target.files?.[0] ?? null);
                setRestoreError("");
                setRestoreResult(null);
              }}
              className="block w-full cursor-pointer rounded-xl border border-border bg-surface px-3 py-2 text-xs text-foreground file:me-3 file:rounded-full file:border-0 file:bg-secondary file:px-3 file:py-1.5 file:text-xs file:font-semibold file:text-foreground hover:file:bg-elevated"
            />
          </div>

          <div>
            <label
              htmlFor="backup-restore-passphrase"
              className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-foreground-secondary"
            >
              <KeyRound aria-hidden="true" className="size-3.5" />
              عبارة المرور لفك التشفير
            </label>
            <input
              id="backup-restore-passphrase"
              type="password"
              autoComplete="off"
              value={restorePassphrase}
              onChange={(e) => {
                setRestorePassphrase(e.target.value);
                setRestoreError("");
                setRestoreResult(null);
              }}
              placeholder="أدخل عبارة المرور المستخدمة عند التصدير..."
              data-ocid="backup.restore_passphrase_input"
              className="admin-input min-h-11 w-full px-3 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
            />
          </div>

          <button
            type="submit"
            disabled={!restoreValid || restoreBusy}
            data-ocid="backup.restore_submit_button"
            className="inline-flex min-h-11 w-full items-center justify-center gap-2 rounded-full border border-destructive/40 bg-destructive/15 px-5 text-sm font-bold text-destructive transition-colors hover:bg-destructive/25 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
          >
            <Upload aria-hidden="true" className="size-4" />
            {restoreBusy
              ? "جارٍ فك التشفير والاستعادة..."
              : "استعادة من ملف .botlink"}
          </button>

          {restoreError ? (
            <p
              role="alert"
              data-ocid="backup.restore_error_state"
              className="text-xs text-destructive"
            >
              {restoreError}
            </p>
          ) : null}

          {restoreResult ? (
            <output
              data-ocid="backup.restore_success_state"
              className="block rounded-xl border border-emerald-500/35 bg-emerald-500/10 p-3 text-xs text-emerald-300 tabular"
            >
              تمت الاستعادة بنجاح:{" "}
              {formatNumberAr(restoreResult.groupsRestored)} مجموعة ·{" "}
              {formatNumberAr(restoreResult.membersRestored)} عضو ·{" "}
              {formatNumberAr(restoreResult.messagesRestored)} رسالة.
            </output>
          ) : null}
        </form>
      </section>

      {/* Explicit confirmation dialog before overwriting active SQLite state */}
      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent
          dir="rtl"
          data-ocid="backup.restore_confirm_dialog"
          className="border-border bg-card text-foreground sm:max-w-md"
        >
          <AlertDialogHeader className="text-start sm:text-start">
            <AlertDialogTitle className="font-display text-lg font-bold text-destructive">
              تأكيد استعادة النسخة الاحتياطية
            </AlertDialogTitle>
            <AlertDialogDescription className="text-sm leading-relaxed text-muted-foreground">
              ستستبدل هذه العملية جميع المجموعات والرسائل والأعضاء الحاليين
              بمحتوى ملف النسخة الاحتياطية{" "}
              <span className="font-semibold text-foreground">
                {restoreFile?.name ?? ".botlink"}
              </span>
              . لا يمكن التراجع بعد الاعتماد.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter className="flex-row-reverse justify-start gap-2 sm:justify-start">
            <AlertDialogAction
              data-ocid="backup.restore_confirm_button"
              onClick={handleConfirmRestore}
              className="rounded-full bg-destructive font-bold text-background hover:bg-destructive/90"
            >
              تأكيد الاستعادة الآن
            </AlertDialogAction>
            <AlertDialogCancel
              data-ocid="backup.restore_cancel_button"
              className="rounded-full border-border bg-secondary text-secondary-foreground hover:bg-accent"
            >
              إلغاء
            </AlertDialogCancel>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
