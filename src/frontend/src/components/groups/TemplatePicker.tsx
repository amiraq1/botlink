import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { GroupTemplate } from "@/lib/api";
import {
  accentClass,
  formatNumberAr,
  initialOf,
  paletteColor,
} from "@/lib/convert";
import {
  TEMPLATE_FILTERS,
  type TemplateFilter,
  filterTemplates,
  localeBadgeAr,
  policySummaryAr,
} from "@/lib/templates";
import { cn } from "@/lib/utils";
import { AlertCircle, Check, UserPlus } from "lucide-react";

interface TemplatePickerProps {
  templates: GroupTemplate[];
  loading: boolean;
  error: boolean;
  filter: TemplateFilter;
  onFilterChange: (filter: TemplateFilter) => void;
  selectedSlug: string | null;
  onSelect: (slug: string) => void;
  onAddHuman?: () => void;
  canAddHuman: boolean;
}

/**
 * RTL template cards with a quick language filter. Each card is a radio input
 * so keyboard users can move through the list with the arrow keys.
 */
export default function TemplatePicker({
  templates,
  loading,
  error,
  filter,
  onFilterChange,
  selectedSlug,
  onSelect,
  onAddHuman,
  canAddHuman,
}: TemplatePickerProps) {
  const visible = filterTemplates(templates, filter);

  return (
    <section data-ocid="groups.template_picker" className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-xs font-semibold text-foreground-secondary">
          القوالب الجاهزة
        </h3>
        <fieldset className="flex min-w-0 flex-wrap items-center gap-1 rounded-full border border-border bg-surface/70 p-1">
          <legend className="sr-only">تصفية القوالب حسب اللغة</legend>
          {TEMPLATE_FILTERS.map((item) => {
            const active = filter === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-pressed={active}
                data-ocid={`groups.template_filter.${item.id}`}
                onClick={() => onFilterChange(item.id)}
                className={cn(
                  "min-h-6 rounded-full px-3 text-2xs font-semibold transition-colors duration-fast",
                  active
                    ? "bg-primary text-primary-foreground"
                    : "text-muted-foreground hover:bg-secondary hover:text-foreground",
                )}
              >
                {item.label}
              </button>
            );
          })}
        </fieldset>
      </div>

      {loading ? (
        <output
          data-ocid="groups.template_loading_state"
          className="block rounded-lg border border-border bg-surface/50 p-3 text-xs text-muted-foreground"
        >
          جارٍ تحميل القوالب…
        </output>
      ) : error ? (
        <div
          role="alert"
          data-ocid="groups.template_error_state"
          className="flex items-start gap-2 rounded-lg border border-destructive/40 bg-destructive/10 p-3 text-xs font-medium text-destructive"
        >
          <AlertCircle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          <span>تعذر تحميل القوالب. يمكنك المتابعة بمجموعة مخصصة.</span>
        </div>
      ) : visible.length === 0 ? (
        <p className="rounded-lg border border-border bg-surface/50 p-3 text-xs text-muted-foreground">
          لا يوجد قالب بهذه اللغة.
        </p>
      ) : (
        <ul className="grid min-w-0 gap-2">
          {visible.map((tpl) => {
            const selected = selectedSlug === tpl.slug;
            return (
              <li key={tpl.slug} className="min-w-0">
                <label
                  data-ocid={`groups.template_card.${tpl.slug}`}
                  className={cn(
                    "flex h-full min-w-0 cursor-pointer flex-col gap-2 rounded-lg border p-3 transition-[border-color,background-color,box-shadow] duration-fast ease-out",
                    selected
                      ? "border-primary/60 bg-primary/10 shadow-glow"
                      : "border-border bg-surface/50 hover:border-border-strong hover:bg-secondary",
                  )}
                >
                  <span className="flex items-start justify-between gap-2">
                    <span className="min-w-0">
                      <span
                        dir="auto"
                        className="block truncate text-sm font-bold text-foreground"
                      >
                        {tpl.name}
                      </span>
                      <span className="mt-0.5 block text-2xs text-muted-foreground">
                        {tpl.category}
                      </span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1.5">
                      <Badge
                        tone={tpl.locale === "ar" ? "primary" : "muted"}
                        size="sm"
                        className="font-mono text-2xs"
                      >
                        {localeBadgeAr(tpl.locale)}
                      </Badge>
                      <input
                        type="radio"
                        name="group-template"
                        value={tpl.slug}
                        checked={selected}
                        onChange={() => onSelect(tpl.slug)}
                        className="size-6 shrink-0 accent-[oklch(var(--primary))]"
                      />
                    </span>
                  </span>

                  <span
                    dir="auto"
                    className="block text-2xs leading-relaxed text-muted-foreground"
                  >
                    {tpl.description}
                  </span>

                  <span className="flex flex-wrap gap-1">
                    {policySummaryAr(tpl).map((line) => (
                      <span
                        key={line}
                        className="rounded-full border border-border-subtle bg-background/50 px-2 py-0.5 text-2xs text-foreground-secondary"
                      >
                        {line}
                      </span>
                    ))}
                  </span>

                  <span className="mt-auto flex flex-wrap items-center gap-1.5">
                    {tpl.suggestedPersonas.map((persona, index) => (
                      <span
                        key={persona.slug}
                        className={accentClass(paletteColor(index))}
                        title={`${persona.name} — ${persona.roleTitle}`}
                      >
                        <span className="inline-flex items-center gap-1 rounded-full border border-bot/40 bg-bot-soft px-2 py-0.5 text-2xs text-bot">
                          <span
                            aria-hidden="true"
                            className="flex size-4 items-center justify-center rounded-full bg-bot/20 text-[9px] font-bold"
                          >
                            {initialOf(persona.name)}
                          </span>
                          {persona.roleTitle}
                        </span>
                      </span>
                    ))}
                  </span>

                  <span className="block text-2xs text-muted-foreground">
                    الأعضاء: {formatNumberAr(tpl.minMembers)}–
                    {formatNumberAr(tpl.maxMembers)}
                  </span>

                  {selected ? (
                    <span className="flex items-center gap-1 text-2xs font-semibold text-success">
                      <Check aria-hidden="true" className="size-3.5" />
                      القالب المحدد
                    </span>
                  ) : null}
                </label>
              </li>
            );
          })}
        </ul>
      )}

      {onAddHuman ? (
        <div className="min-w-0">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            data-ocid="groups.add_human_button"
            disabled={!canAddHuman}
            onClick={onAddHuman}
            className="w-full sm:w-auto"
          >
            <UserPlus aria-hidden="true" className="size-3.5" />
            إضافة عضو بشري
          </Button>
          {!canAddHuman ? (
            <p className="mt-1 text-2xs text-warning">
              وصلت إلى الحد الأقصى لعدد الأعضاء.
            </p>
          ) : null}
        </div>
      ) : null}
    </section>
  );
}
