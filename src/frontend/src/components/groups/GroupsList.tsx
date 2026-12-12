import {
  DeleteGroupDialog,
  type DeleteGroupTarget,
} from "@/components/DeleteGroupDialog";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/empty-state";
import {
  GroupStatusIcon,
  STATUS_BADGE_TONE,
} from "@/components/ui/group-status-badge";
import { Skeleton } from "@/components/ui/skeleton";
import { useGroups } from "@/hooks/useAdminQueries";
import { GroupStatus, type GroupSummary } from "@/lib/api";
import { formatNumberAr, groupStatusTone } from "@/lib/convert";
import { readLastGroupId } from "@/lib/lastGroup";
import { cn } from "@/lib/utils";
import {
  AlertCircle,
  ArrowUpDown,
  ListFilter,
  MessagesSquare,
  Plus,
  RefreshCw,
  Search,
  SearchX,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import GroupCard from "./GroupCard";

const SKELETON_IDS = [
  "group-skeleton-a",
  "group-skeleton-b",
  "group-skeleton-c",
  "group-skeleton-d",
];

type StatusFilter = "all" | GroupStatus;

const STATUS_FILTERS: ReadonlyArray<{ value: StatusFilter; label: string }> = [
  { value: "all", label: "الكل" },
  { value: GroupStatus.running, label: "نشطة" },
  { value: GroupStatus.waiting_for_leader, label: "بانتظار القائد" },
  { value: GroupStatus.paused, label: "متوقفة مؤقتاً" },
  { value: GroupStatus.completed, label: "مكتملة" },
  { value: GroupStatus.stopped, label: "متوقفة" },
];

/** Selected filter chips reuse the exact status tones of the card badges. */
function filterChipTone(value: StatusFilter): string {
  if (value === "all") return "border-primary/50 bg-primary/15 text-primary";
  const tone = STATUS_BADGE_TONE[groupStatusTone(value)];
  switch (tone) {
    case "success":
      return "border-success/45 bg-success/15 text-success";
    case "warning":
      return "border-warning/45 bg-warning/15 text-warning";
    case "primary":
      return "border-primary/50 bg-primary/15 text-primary";
    default:
      return "border-border-strong bg-muted text-foreground-secondary";
  }
}

/**
 * Deterministic order: last activity desc, then createdAt desc, then id desc.
 */
function compareGroupsDeterministic(a: GroupSummary, b: GroupSummary): number {
  const aActivity = a.updatedAt || 0;
  const bActivity = b.updatedAt || 0;
  if (bActivity !== aActivity) return bActivity - aActivity;

  const aCreated = a.createdAt || 0;
  const bCreated = b.createdAt || 0;
  if (bCreated !== aCreated) return bCreated - aCreated;

  return b.id - a.id;
}

export default function GroupsList() {
  const { data, isLoading, isError, refetch } = useGroups();
  const [manualRetry, setManualRetry] = useState(false);
  const [search, setSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [deleteTarget, setDeleteTarget] = useState<DeleteGroupTarget | null>(
    null,
  );
  // Read once: the marker only needs to reflect the last visit on this device.
  const [currentGroupId] = useState<number | null>(() => readLastGroupId());

  // Keep a stable display order once the user starts viewing the list so
  // background polls update card metrics in place without sudden row jumps.
  const [pinnedOrder, setPinnedOrder] = useState<number[] | null>(null);
  const needsResyncRef = useRef(false);

  const deterministicSorted = useMemo(() => {
    if (!data) return [];
    return [...data].sort(compareGroupsDeterministic);
  }, [data]);

  const deterministicIds = useMemo(
    () => deterministicSorted.map((g) => g.id),
    [deterministicSorted],
  );

  useEffect(() => {
    if (!data) return;
    if (pinnedOrder === null || needsResyncRef.current) {
      needsResyncRef.current = false;
      setPinnedOrder(deterministicIds);
    }
  }, [data, deterministicIds, pinnedOrder]);

  const orderedGroups = useMemo(() => {
    if (deterministicSorted.length === 0) return [];
    if (!pinnedOrder) return deterministicSorted;
    const byId = new Map(deterministicSorted.map((g) => [g.id, g]));
    const pinnedSet = new Set(pinnedOrder);
    const result: GroupSummary[] = [];
    // Newly created groups appear deterministically first; existing rows hold
    // their relative positions until the admin refreshes or applies the sort.
    for (const g of deterministicSorted) {
      if (!pinnedSet.has(g.id)) result.push(g);
    }
    for (const id of pinnedOrder) {
      const item = byId.get(id);
      if (item) result.push(item);
    }
    return result;
  }, [deterministicSorted, pinnedOrder]);

  const orderDrifted = useMemo(() => {
    if (!pinnedOrder || orderedGroups.length !== deterministicSorted.length) {
      return false;
    }
    return orderedGroups.some(
      (g, idx) => deterministicSorted[idx]?.id !== g.id,
    );
  }, [deterministicSorted, orderedGroups, pinnedOrder]);

  const query = search.trim().toLowerCase();
  const hasActiveFilter = query.length > 0 || statusFilter !== "all";

  const filteredGroups = useMemo(() => {
    return orderedGroups.filter((group) => {
      if (statusFilter !== "all" && group.status !== statusFilter) return false;
      if (query.length > 0) {
        const matchesName = group.name.toLowerCase().includes(query);
        const matchesId =
          `#${group.id}`.includes(query) || String(group.id) === query;
        if (!matchesName && !matchesId) return false;
      }
      return true;
    });
  }, [orderedGroups, query, statusFilter]);

  const handleRetry = () => {
    if (manualRetry) return;
    needsResyncRef.current = true;
    setManualRetry(true);
    void refetch().finally(() => setManualRetry(false));
  };

  const applyLatestOrder = () => {
    setPinnedOrder(deterministicIds);
  };

  const clearFilters = () => {
    setSearch("");
    setStatusFilter("all");
  };

  const handleRequestDelete = useCallback((group: GroupSummary) => {
    setDeleteTarget({
      id: group.id,
      name: group.name,
      memberCount: group.memberCount,
      messageCount: group.messageCount ?? 0,
    });
  }, []);

  return (
    <section
      aria-labelledby="groups-list-title"
      className="flex flex-col gap-4"
    >
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2
            id="groups-list-title"
            className="font-display text-xl font-bold text-foreground"
          >
            مجموعاتك
          </h2>
          <p className="mt-0.5 text-sm text-muted-foreground">
            {data && data.length > 0
              ? `${formatNumberAr(data.length)} مجموعة قيد التشغيل والمتابعة`
              : "كل محادثات البوتات في مكان واحد"}
          </p>
        </div>
        <Button
          asChild
          variant="secondary"
          size="sm"
          className="shrink-0"
          data-ocid="groups.create_button"
        >
          <a href="#create-group">
            <Plus aria-hidden="true" className="size-3.5" />
            إنشاء مجموعة
          </a>
        </Button>
      </div>

      {data && data.length > 0 ? (
        <div
          data-ocid="groups.filters_bar"
          className="flex flex-col gap-2.5 rounded-xl border border-border-subtle bg-surface/50 p-3"
        >
          <div className="relative">
            <Search
              aria-hidden="true"
              className="pointer-events-none absolute inset-y-0 start-3 my-auto size-4 text-muted-foreground"
            />
            <input
              type="text"
              inputMode="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              data-ocid="groups.search_input"
              aria-label="ابحث باسم المجموعة"
              placeholder="ابحث باسم المجموعة أو #المعرّف…"
              className="admin-input h-10 w-full ps-9 pe-9 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
            />
            {search.length > 0 ? (
              <button
                type="button"
                data-ocid="groups.search_clear_button"
                aria-label="مسح البحث"
                onClick={() => setSearch("")}
                className="absolute inset-y-0 end-1.5 my-auto flex size-7 items-center justify-center rounded-full text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
              >
                <X aria-hidden="true" className="size-3.5" />
              </button>
            ) : null}
          </div>
          <fieldset
            data-ocid="groups.status_filter"
            className="flex w-full min-w-0 flex-wrap items-center gap-1.5"
          >
            <legend className="sr-only">تصفية حسب الحالة</legend>
            {STATUS_FILTERS.map((opt) => {
              const selected = statusFilter === opt.value;
              return (
                <button
                  key={opt.value}
                  type="button"
                  aria-pressed={selected}
                  data-ocid={`groups.filter.${opt.value}`}
                  onClick={() => setStatusFilter(opt.value)}
                  className={cn(
                    "inline-flex min-h-8 shrink-0 items-center gap-1.5 rounded-full border px-3 text-xs font-semibold transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
                    selected
                      ? filterChipTone(opt.value)
                      : "border-border bg-card text-muted-foreground hover:bg-secondary hover:text-foreground",
                  )}
                >
                  {opt.value === "all" ? (
                    <ListFilter aria-hidden="true" className="size-3.5" />
                  ) : (
                    <GroupStatusIcon status={opt.value} className="size-3.5" />
                  )}
                  {opt.label}
                </button>
              );
            })}
          </fieldset>
        </div>
      ) : null}

      {isLoading ? (
        <ul
          data-ocid="groups.loading_state"
          aria-busy="true"
          aria-label="جارٍ تحميل المجموعات"
          className="grid gap-4 sm:grid-cols-2"
        >
          {SKELETON_IDS.map((id) => (
            <li key={id} className="admin-card space-y-3 p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="flex-1 space-y-2">
                  <Skeleton className="h-4 w-2/3" />
                  <Skeleton className="h-3 w-1/2" />
                </div>
                <Skeleton className="h-5 w-16 rounded-full" />
              </div>
              <Skeleton className="h-1.5 w-full rounded-full" />
              <Skeleton className="h-3 w-3/4" />
              <Skeleton className="h-9 w-28 rounded-full" />
            </li>
          ))}
        </ul>
      ) : isError && (!data || data.length === 0) ? (
        <EmptyState
          ocid="groups.error_state"
          icon={<AlertCircle />}
          title="تعذر تحميل المجموعات"
          description="لم يستجب الخادم. تحقق من الاتصال ثم أعد المحاولة."
          action={
            <Button
              variant="secondary"
              data-ocid="groups.retry_button"
              onClick={handleRetry}
              loading={manualRetry}
            >
              <RefreshCw aria-hidden="true" className="size-4" />
              إعادة المحاولة
            </Button>
          }
        />
      ) : !data || data.length === 0 ? (
        <EmptyState
          ocid="groups.empty_state"
          icon={<MessagesSquare />}
          title="لا توجد مجموعات بعد"
          description="أنشئ مجموعتك الأولى من بطاقة الإنشاء المجاورة، أضف من ٢ إلى ١٠ بوتات، وابدأ أول محادثة جماعية."
          action={
            <div className="flex flex-wrap items-center justify-center gap-2">
              <Button asChild>
                <a href="#create-group" data-ocid="groups.empty_create_button">
                  <Plus aria-hidden="true" className="size-4" />
                  إنشاء أول مجموعة
                </a>
              </Button>
              <Button
                type="button"
                variant="secondary"
                data-ocid="groups.empty_refresh_button"
                onClick={handleRetry}
                loading={manualRetry}
              >
                <RefreshCw aria-hidden="true" className="size-4" />
                تحديث القائمة
              </Button>
            </div>
          }
        />
      ) : (
        <div className="flex flex-col gap-3">
          {isError ? (
            <div
              role="alert"
              data-ocid="groups.error_state"
              className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-destructive/30 bg-destructive/10 px-4 py-3 text-xs text-foreground"
            >
              <div className="flex min-w-0 items-center gap-2">
                <AlertCircle
                  aria-hidden="true"
                  className="size-4 shrink-0 text-destructive"
                />
                <span>
                  تعذر تحديث المجموعات من الخادم. المعروض هو آخر بيانات محمّلة.
                </span>
              </div>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                data-ocid="groups.retry_button"
                onClick={handleRetry}
                loading={manualRetry}
              >
                <RefreshCw aria-hidden="true" className="size-3.5" />
                إعادة المحاولة
              </Button>
            </div>
          ) : null}

          {orderDrifted ? (
            <div
              data-ocid="groups.reorder_banner"
              className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-primary/30 bg-primary/10 px-3.5 py-2.5 text-xs text-foreground"
            >
              <span>تغيّر نشاط بعض المجموعات في الخلفية.</span>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                data-ocid="groups.apply_sort_button"
                onClick={applyLatestOrder}
              >
                <ArrowUpDown aria-hidden="true" className="size-3.5" />
                تحديث الترتيب
              </Button>
            </div>
          ) : null}

          {filteredGroups.length === 0 ? (
            <EmptyState
              ocid="groups.no_results_state"
              icon={<SearchX />}
              title="لا نتائج مطابقة"
              description="لا توجد مجموعة تطابق بحثك أو الفلتر المحدد."
              action={
                hasActiveFilter ? (
                  <Button
                    type="button"
                    variant="secondary"
                    data-ocid="groups.clear_filter_button"
                    onClick={clearFilters}
                  >
                    <X aria-hidden="true" className="size-4" />
                    مسح الفلتر
                  </Button>
                ) : null
              }
            />
          ) : (
            <ul
              data-ocid="groups.list"
              className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-2"
            >
              {filteredGroups.map((group, index) => (
                <GroupCard
                  key={group.id.toString()}
                  group={group}
                  position={index + 1}
                  isCurrent={currentGroupId === group.id}
                  onDelete={handleRequestDelete}
                />
              ))}
            </ul>
          )}
        </div>
      )}
      <DeleteGroupDialog
        target={deleteTarget}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      />
    </section>
  );
}
