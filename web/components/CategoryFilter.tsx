"use client";

import { Check } from "lucide-react";
import { useCallback, useState } from "react";
import { EXCLUDE_PARAM, excludedQuery } from "@/lib/categoryFilter";
import { cn } from "@/lib/utils";

// Excluded categories, kept in the URL (?exclude=Rent,Tax) so a reload or a shared link keeps them.
export function useExcluded(initial: string[]) {
  const [excluded, setExcluded] = useState<ReadonlySet<string>>(() => new Set(initial));
  const update = useCallback((next: ReadonlySet<string>) => {
    setExcluded(next);
    const params = new URLSearchParams(window.location.search);
    if (next.size) params.set(EXCLUDE_PARAM, excludedQuery(next));
    else params.delete(EXCLUDE_PARAM);
    const query = params.toString();
    window.history.replaceState(null, "", query ? `${window.location.pathname}?${query}` : window.location.pathname);
  }, []);
  return [excluded, update] as const;
}

export function CategoryFilter({
  categories,
  excluded,
  onChange,
}: {
  categories: string[];
  excluded: ReadonlySet<string>;
  onChange: (next: ReadonlySet<string>) => void;
}) {
  if (categories.length === 0) return null;
  const toggle = (category: string) => {
    const next = new Set(excluded);
    if (next.has(category)) next.delete(category);
    else next.add(category);
    onChange(next);
  };
  return (
    <div role="group" aria-label="Categories to include" className="flex flex-wrap items-center gap-2">
      <span className="mr-1 text-sm text-muted">Categories</span>
      {categories.map((category) => {
        const on = !excluded.has(category);
        return (
          <button
            key={category}
            type="button"
            aria-pressed={on}
            onClick={() => toggle(category)}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-sm transition-colors",
              on
                ? "border-accent/50 bg-accent/10 text-foreground hover:bg-accent/20"
                : "border-border text-muted line-through decoration-muted/70 hover:bg-surface-raised",
            )}
          >
            {on ? <Check aria-hidden="true" className="size-3.5 text-accent" /> : null}
            {category}
          </button>
        );
      })}
      {excluded.size ? (
        <button
          type="button"
          onClick={() => onChange(new Set())}
          className="text-sm font-medium text-accent underline underline-offset-4"
        >
          Show all
        </button>
      ) : null}
    </div>
  );
}

// Said under the filter while something is left out, so the numbers on screen are never mistaken
// for the full picture.
export function ExcludedNote({ excluded }: { excluded: ReadonlySet<string> }) {
  if (excluded.size === 0) return null;
  return (
    <p role="status" className="text-sm text-warning">
      Leaving out {[...excluded].sort().join(", ")}. This only changes this page: the Overview and warnings still count everything.
    </p>
  );
}
