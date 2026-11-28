export type Theme = "light" | "dark" | "system";

// The browser-side copy of the choice, so the right theme is painted before any request finishes.
export const THEME_KEY = "kerdos-theme";
// Fired on window when the stored choice changes, so every toggle on the page stays in step.
export const THEME_EVENT = "kerdos-theme-change";

export function parseTheme(value: unknown): Theme {
  return value === "light" || value === "dark" ? value : "system";
}

export function resolveTheme(theme: Theme, prefersDark: boolean): "light" | "dark" {
  return theme === "system" ? (prefersDark ? "dark" : "light") : theme;
}

export function readStoredTheme(storage: Pick<Storage, "getItem"> | undefined): Theme {
  try {
    return parseTheme(storage?.getItem(THEME_KEY));
  } catch {
    return "system";
  }
}

export function storeTheme(storage: Pick<Storage, "setItem"> | undefined, theme: Theme): void {
  try {
    storage?.setItem(THEME_KEY, theme);
  } catch {
    // Storage can be blocked (private windows); the choice then lasts for this page only.
  }
}

type Root = { dataset: Record<string, string | undefined>; style: { colorScheme?: string } };

export function applyTheme(theme: Theme, root: Root, prefersDark: boolean): void {
  const resolved = resolveTheme(theme, prefersDark);
  root.dataset.theme = resolved;
  root.style.colorScheme = resolved;
}

// Runs in <head> before first paint (see app/layout.tsx). Same rules as readStoredTheme and
// resolveTheme, written out because it cannot import anything.
export const themeInitScript = `(function(){var t=null;try{t=localStorage.getItem("${THEME_KEY}")}catch(e){}if(t!=="light"&&t!=="dark")t="system";var d=t==="dark"||(t==="system"&&matchMedia("(prefers-color-scheme: dark)").matches);var r=document.documentElement;r.dataset.theme=d?"dark":"light";r.style.colorScheme=d?"dark":"light"})()`;
