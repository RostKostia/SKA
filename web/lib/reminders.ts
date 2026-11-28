import type { MyReminderSettings, ReminderRule } from "@/lib/api/types";

type Get = (name: string) => string;
type Fail = { error: string };

const DAYS_HELP = "Days before the due date must be different whole numbers from 1 to 60, like 7, 1.";

// "7, 1" -> [7, 1], biggest first. null when it is not a list of different whole numbers from 1 to 60.
export function parseDays(input: string): number[] | null {
  const tokens = input.split(/[,\s]+/).filter(Boolean);
  const days: number[] = [];
  for (const token of tokens) {
    if (!/^\d+$/.test(token)) return null;
    const n = Number(token);
    if (n < 1 || n > 60 || days.includes(n)) return null;
    days.push(n);
  }
  return days.sort((a, b) => b - a);
}

export function formatDays(days: number[]): string {
  return days.join(", ");
}

function whole(value: string, lo: number, hi: number): number | null {
  if (!/^\d+$/.test(value.trim())) return null;
  const n = Number(value);
  return n >= lo && n <= hi ? n : null;
}

// The schedule form on the reminders page.
export function settingsFromForm(get: Get): { settings: Omit<MyReminderSettings, "custom"> } | Fail {
  const days = parseDays(get("before_due_days"));
  if (!days) return { error: DAYS_HELP };
  const first = whole(get("first_after_due_days"), 0, 60);
  if (first === null) return { error: "The first reminder after the due date must be a whole number of days from 0 to 60." };
  const every = whole(get("every_days"), 1, 60);
  if (every === null) return { error: "Days between overdue reminders (every) must be a whole number from 1 to 60." };
  const max = whole(get("max_reminders"), 1, 20);
  if (max === null) return { error: "The maximum number of reminders must be a whole number from 1 to 20." };
  return {
    settings: {
      enabled: Boolean(get("enabled")),
      before_due_days: days,
      on_due_date: Boolean(get("on_due_date")),
      first_after_due_days: first,
      every_days: every,
      max_reminders: max,
      timezone: get("timezone").trim(),
      quiet_from: get("quiet_from").trim(),
      quiet_to: get("quiet_to").trim(),
    },
  };
}

const yesNo = (value: string): boolean | undefined => (value === "yes" ? true : value === "no" ? false : undefined);

// An invoice's override, or a bulk change, from its form. Blank fields are left out, so those parts
// keep following the owner's setting.
export function ruleFromForm(get: Get): { rule: ReminderRule } | Fail {
  const rule: ReminderRule = {};
  const enabled = yesNo(get("enabled"));
  if (enabled !== undefined) rule.enabled = enabled;
  const onDue = yesNo(get("on_due_date"));
  if (onDue !== undefined) rule.on_due_date = onDue;
  if (get("before_due_days").trim()) {
    const days = parseDays(get("before_due_days"));
    if (!days) return { error: DAYS_HELP };
    rule.before_due_days = days;
  }
  for (const [name, lo, hi, label] of [
    ["first_after_due_days", 0, 60, "The first reminder after the due date"],
    ["every_days", 1, 60, "Days between overdue reminders"],
    ["max_reminders", 1, 20, "The maximum number of reminders"],
  ] as const) {
    const raw = get(name).trim();
    if (!raw) continue;
    const n = whole(raw, lo, hi);
    if (n === null) return { error: `${label} must be a whole number from ${lo} to ${hi}.` };
    rule[name] = n;
  }
  const subject = get("subject").trim();
  const body = get("body").trim();
  if (Boolean(subject) !== Boolean(body)) return { error: "Give both a subject and a message, or leave both empty." };
  if (subject) {
    rule.subject = subject;
    rule.body = body;
  }
  return { rule };
}
