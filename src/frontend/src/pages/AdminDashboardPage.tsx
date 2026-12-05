import EncryptedBackupPanel from "@/components/backup/EncryptedBackupPanel";
import CreateGroupCard from "@/components/groups/CreateGroupCard";
import GroupsList from "@/components/groups/GroupsList";
import ManagedAgentsManagement from "@/components/managed/ManagedAgentsManagement";
import ToolsManagement from "@/components/tools/ToolsManagement";
import { cn } from "@/lib/utils";
import { Bot, MessageSquare, ShieldCheck, Wrench } from "lucide-react";
import { useState } from "react";

const TABS = [
  { id: "groups", label: "المجموعات", icon: MessageSquare },
  { id: "tools", label: "الأدوات", icon: Wrench },
  { id: "managed", label: "الوكلاء المُدارون", icon: Bot },
  { id: "backup", label: "النسخ الاحتياطي", icon: ShieldCheck },
] as const;

export default function AdminDashboardPage() {
  const [activeTab, setActiveTab] = useState<
    "groups" | "tools" | "managed" | "backup"
  >("groups");

  return (
    <div
      data-ocid="dashboard.page"
      dir="rtl"
      className="mx-auto flex w-full max-w-7xl flex-col gap-6 px-4 py-6 md:px-6 md:py-8"
    >
      <header className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="font-display text-2xl font-bold text-foreground">
            لوحة التحكم
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            أنشئ مجموعات البوتات وتابع أدوارها ورسائلها مباشرة.
          </p>
        </div>
        <div
          role="tablist"
          aria-label="أقسام لوحة التحكم"
          className="flex w-full flex-wrap items-center gap-1 rounded-2xl border border-border bg-surface/70 p-1 sm:inline-flex sm:w-fit sm:flex-nowrap sm:rounded-full"
        >
          {TABS.map((tab) => {
            const active = activeTab === tab.id;
            const Icon = tab.icon;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={active}
                data-ocid={`dashboard.tab_${tab.id}`}
                onClick={() => setActiveTab(tab.id)}
                className={cn(
                  "inline-flex min-h-9 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-full px-3 text-xs font-semibold transition-[background-color,color,box-shadow] duration-fast ease-out sm:flex-initial sm:gap-2 sm:px-4 sm:text-sm",
                  active
                    ? "bg-primary text-primary-foreground shadow-xs"
                    : "text-muted-foreground hover:bg-secondary hover:text-foreground",
                )}
              >
                <Icon aria-hidden="true" className="size-4" />
                {tab.label}
              </button>
            );
          })}
        </div>
      </header>

      {activeTab === "groups" ? (
        <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,26rem)] xl:items-start">
          <div className="min-w-0">
            <GroupsList />
          </div>
          <div className="min-w-0 xl:sticky xl:top-6">
            <CreateGroupCard />
          </div>
        </div>
      ) : activeTab === "tools" ? (
        <ToolsManagement />
      ) : activeTab === "managed" ? (
        <ManagedAgentsManagement />
      ) : (
        <EncryptedBackupPanel />
      )}
    </div>
  );
}
