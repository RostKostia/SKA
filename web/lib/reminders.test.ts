import { describe, expect, it } from "vitest";
import { formatDays, parseDays, ruleFromForm, settingsFromForm } from "./reminders";

const form = (values: Record<string, string>) => (name: string) => values[name] ?? "";

describe("parseDays", () => {
  it("reads a comma or space separated list, biggest first", () => {
    expect(parseDays("7, 1")).toEqual([7, 1]);
    expect(parseDays("1 7 3")).toEqual([7, 3, 1]);
    expect(parseDays("")).toEqual([]);
  });

  it("rejects anything that is not 1 to 60 days, or repeats a day", () => {
    for (const bad of ["a", "0", "61", "-2", "3, 3", "1.5", "7;1"]) expect(parseDays(bad)).toBeNull();
  });
});

describe("formatDays", () => {
  it("writes the list back the way parseDays reads it", () => {
    expect(formatDays([7, 1])).toBe("7, 1");
    expect(formatDays([])).toBe("");
  });
});

describe("settingsFromForm", () => {
  const valid = { enabled: "on", before_due_days: "7, 1", on_due_date: "on", first_after_due_days: "3", every_days: "3", max_reminders: "5", timezone: "Asia/Nicosia", quiet_from: "21:00", quiet_to: "08:00" };

  it("turns the schedule form into the API's settings", () => {
    expect(settingsFromForm(form(valid))).toEqual({
      settings: { enabled: true, before_due_days: [7, 1], on_due_date: true, first_after_due_days: 3, every_days: 3, max_reminders: 5, timezone: "Asia/Nicosia", quiet_from: "21:00", quiet_to: "08:00" },
    });
  });

  it("reads unticked boxes as off", () => {
    const result = settingsFromForm(form({ ...valid, enabled: "", on_due_date: "" }));
    expect("settings" in result && result.settings.enabled === false && result.settings.on_due_date === false).toBe(true);
  });

  it("explains a bad list of days", () => {
    expect(settingsFromForm(form({ ...valid, before_due_days: "7, x" }))).toEqual({ error: "Days before the due date must be different whole numbers from 1 to 60, like 7, 1." });
  });

  it("explains a missing number", () => {
    expect(settingsFromForm(form({ ...valid, every_days: "" }))).toMatchObject({ error: expect.stringContaining("every") });
  });
});

describe("ruleFromForm", () => {
  it("leaves out what is blank, so the invoice keeps following its owner's setting", () => {
    expect(ruleFromForm(form({ every_days: "7" }))).toEqual({ rule: { every_days: 7 } });
    expect(ruleFromForm(form({}))).toEqual({ rule: {} });
  });

  it("reads yes and no, and the wording", () => {
    expect(ruleFromForm(form({ enabled: "no", on_due_date: "yes", before_due_days: "3", subject: "S {{amount}}", body: "B" }))).toEqual({
      rule: { enabled: false, on_due_date: true, before_due_days: [3], subject: "S {{amount}}", body: "B" },
    });
  });

  it("asks for both a subject and a message, or neither", () => {
    expect(ruleFromForm(form({ subject: "only a subject" }))).toEqual({ error: "Give both a subject and a message, or leave both empty." });
  });

  it("rejects numbers out of range", () => {
    expect(ruleFromForm(form({ every_days: "0" }))).toMatchObject({ error: expect.any(String) });
    expect(ruleFromForm(form({ max_reminders: "99" }))).toMatchObject({ error: expect.any(String) });
  });
});
