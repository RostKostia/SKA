"use client";

import { Monitor, Moon, Sun } from "lucide-react";
import { useEffect, useState, useSyncExternalStore } from "react";
import { saveTheme } from "@/app/(app)/actions";
import { applyTheme, readStoredTheme, storeTheme, THEME_EVENT, type Theme } from "@/lib/theme";
import { cn } from "@/lib/utils";

const OPTIONS = [
  { value: "light", label: "Light", icon: Sun },
  { value: "dark", label: "Dark", icon: Moon },
  { value: "system", label: "System", icon: Monitor },
] as const;

const prefersDark = () => window.matchMedia("(prefers-color-scheme: dark)").matches;

// Reading window.localStorage itself can throw when a browser blocks storage.
function storage(): Storage | undefined {
  try {
    return window.localStorage;
  } catch {
    return undefined;
  }
}

function subscribe(onChange: () => void) {
  window.addEventListener("storage", onChange);
  window.addEventListener(THEME_EVENT, onChange);
  return () => {
    window.removeEventListener("storage", onChange);
    window.removeEventListener(THEME_EVENT, onChange);
  };
}

// serverTheme is the signed-in user's saved choice: it wins over this browser's and every change is
// saved back. Without it (signed-out pages) the choice lives only in this browser.
export function ThemeToggle({ serverTheme, className }: { serverTheme?: Theme; className?: string }) {
  const stored = useSyncExternalStore(subscribe, () => readStoredTheme(storage()), (): Theme => "system");
  // The latest click, kept for browsers that block storage and so cannot echo it back.
  const [clicked, setClicked] = useState<Theme | null>(null);
  const theme = clicked ?? stored;

  useEffect(() => {
    if (serverTheme && serverTheme !== readStoredTheme(storage())) {
      storeTheme(storage(), serverTheme);
      window.dispatchEvent(new Event(THEME_EVENT));
    }
  }, [serverTheme]);

  // Paint the theme, and while following the device follow it live.
  useEffect(() => {
    applyTheme(theme, document.documentElement, prefersDark());
    if (theme !== "system") return;
    const query = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => applyTheme("system", document.documentElement, query.matches);
    query.addEventListener("change", onChange);
    return () => query.removeEventListener("change", onChange);
  }, [theme]);

  function choose(next: Theme) {
    setClicked(next);
    storeTheme(storage(), next);
    window.dispatchEvent(new Event(THEME_EVENT));
    if (serverTheme !== undefined) void saveTheme(next);
  }

  return (
    <div role="radiogroup" aria-label="Theme" className={cn("inline-flex gap-1 rounded-lg border border-border bg-surface p-1", className)}>
      {OPTIONS.map(({ value, label, icon: Icon }) => (
        <button
          key={value}
          type="button"
          role="radio"
          aria-checked={theme === value}
          aria-label={label}
          title={label}
          onClick={() => choose(value)}
          className={cn(
            "grid size-8 place-items-center rounded-md text-muted transition-colors hover:text-foreground",
            theme === value && "bg-surface-raised text-foreground",
          )}
        >
          <Icon className="size-4" aria-hidden="true" />
        </button>
      ))}
    </div>
  );
}
