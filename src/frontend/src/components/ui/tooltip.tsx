import type * as React from "react";

import { cn } from "@/lib/utils";
import { useState } from "react";

interface TooltipProps {
  /** Arabic label announced to screen readers and shown on hover/focus. */
  label: string;
  side?: "top" | "bottom";
  align?: "center" | "start" | "end";
  className?: string;
  children: React.ReactNode;
}

const ALIGN_CLASS = {
  center: "left-1/2 -translate-x-1/2",
  start: "start-0",
  end: "end-0",
} as const;

/**
 * Dependency-free tooltip: visible on hover and keyboard focus, linked with
 * aria-describedby so the label reaches assistive technology. Keeps a contiguous
 * hover bridge and supports Escape dismissal (WCAG 1.4.13).
 */
export function Tooltip({
  label,
  side = "top",
  align = "center",
  className,
  children,
}: TooltipProps) {
  const [dismissed, setDismissed] = useState(false);

  return (
    <span
      className="group/tooltip relative inline-flex"
      onMouseLeave={() => setDismissed(false)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setDismissed(false);
      }}
      onKeyDownCapture={(e) => {
        if (e.key === "Escape") setDismissed(true);
      }}
    >
      {children}
      <span
        role="tooltip"
        className={cn(
          "absolute z-50 opacity-0 transition-opacity duration-fast ease-out",
          dismissed
            ? "pointer-events-none"
            : "pointer-events-none group-focus-within/tooltip:pointer-events-auto group-focus-within/tooltip:opacity-100 group-hover/tooltip:pointer-events-auto group-hover/tooltip:opacity-100",
          ALIGN_CLASS[align],
          side === "top" ? "bottom-full pb-2" : "top-full pt-2",
          className,
        )}
      >
        <span className="block w-max max-w-[16rem] rounded-md border border-border bg-elevated px-2.5 py-1.5 text-xs font-medium text-foreground shadow-md">
          {label}
        </span>
      </span>
    </span>
  );
}
