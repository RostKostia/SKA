import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const css = readFileSync(new URL("../app/globals.css", import.meta.url), "utf8");

// Each theme's tokens live in one block: light in :root, dark in :root[data-theme="dark"].
const BLOCKS = {
  light: /:root\s*\{([^}]*)\}/,
  dark: /:root\[data-theme="dark"\]\s*\{([^}]*)\}/,
} as const;

function token(theme: keyof typeof BLOCKS, name: string): string {
  const block = css.match(BLOCKS[theme]);
  if (!block) throw new Error(`No ${theme} token block in globals.css`);
  const match = block[1].match(new RegExp(`${name}:\\s*(#[0-9a-fA-F]{6})\\b`));
  if (!match) throw new Error(`Token ${name} is not defined as a 6-digit hex in the ${theme} theme`);
  return match[1];
}

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5]
    .map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// Text on its background must meet WCAG AA for body text, in both themes.
const PAIRS: [string, string][] = [
  ["--foreground", "--background"],
  ["--foreground", "--surface"],
  ["--muted", "--background"],
  ["--muted", "--surface"],
  ["--muted", "--surface-raised"],
  ["--accent-foreground", "--accent"],
  ["--danger-foreground", "--danger"],
  ["--accent", "--surface"],
  ["--success", "--surface"],
  ["--warning", "--surface"],
  ["--danger", "--surface"],
  ["--info", "--surface"],
];

describe.each(["light", "dark"] as const)("%s theme tokens", (theme) => {
  it.each(PAIRS)("%s on %s has at least 4.5:1 contrast", (fg, bg) => {
    expect(contrast(token(theme, fg), token(theme, bg))).toBeGreaterThanOrEqual(4.5);
  });
});
