import { describe, expect, it } from "vitest";
import { applyTheme, parseTheme, readStoredTheme, resolveTheme, storeTheme, themeInitScript, THEME_KEY } from "./theme";

describe("parseTheme", () => {
  it("accepts the three themes and falls back to system for anything else", () => {
    expect(parseTheme("light")).toBe("light");
    expect(parseTheme("dark")).toBe("dark");
    expect(parseTheme("system")).toBe("system");
    expect(parseTheme("neon")).toBe("system");
    expect(parseTheme(null)).toBe("system");
    expect(parseTheme(undefined)).toBe("system");
  });
});

describe("resolveTheme", () => {
  it("follows the device only for system", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
    expect(resolveTheme("light", true)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
  });
});

describe("theme persistence", () => {
  it("stores and reads the choice", () => {
    const data: Record<string, string> = {};
    const storage = { getItem: (k: string) => data[k] ?? null, setItem: (k: string, v: string) => void (data[k] = v) };
    storeTheme(storage, "dark");
    expect(data[THEME_KEY]).toBe("dark");
    expect(readStoredTheme(storage)).toBe("dark");
  });

  it("defaults to system when nothing or garbage is stored", () => {
    expect(readStoredTheme({ getItem: () => null })).toBe("system");
    expect(readStoredTheme({ getItem: () => "purple" })).toBe("system");
    expect(readStoredTheme(undefined)).toBe("system");
  });

  it("survives a browser that blocks storage", () => {
    const blocked = {
      getItem: () => {
        throw new Error("blocked");
      },
      setItem: () => {
        throw new Error("blocked");
      },
    };
    expect(readStoredTheme(blocked)).toBe("system");
    expect(() => storeTheme(blocked, "dark")).not.toThrow();
  });
});

describe("applyTheme", () => {
  it("sets the resolved theme on the root element", () => {
    const root = { dataset: {} as Record<string, string>, style: {} as Record<string, string> };
    applyTheme("system", root, true);
    expect(root.dataset.theme).toBe("dark");
    expect(root.style.colorScheme).toBe("dark");
    applyTheme("light", root, true);
    expect(root.dataset.theme).toBe("light");
  });
});

// The inline script runs before first paint, so a wrong theme never flashes.
describe("themeInitScript", () => {
  function run(stored: string | null | "throw", prefersDark: boolean) {
    const root = { dataset: {} as Record<string, string>, style: {} as Record<string, string> };
    const localStorage = {
      getItem: () => {
        if (stored === "throw") throw new Error("blocked");
        return stored;
      },
    };
    const matchMedia = () => ({ matches: prefersDark });
    new Function("localStorage", "matchMedia", "document", themeInitScript)(localStorage, matchMedia, { documentElement: root });
    return root.dataset.theme;
  }

  it("uses the stored choice", () => {
    expect(run("dark", false)).toBe("dark");
    expect(run("light", true)).toBe("light");
  });

  it("follows the device when the choice is system or missing", () => {
    expect(run("system", true)).toBe("dark");
    expect(run(null, true)).toBe("dark");
    expect(run(null, false)).toBe("light");
  });

  it("still follows the device when storage is blocked", () => {
    expect(run("throw", true)).toBe("dark");
  });
});
