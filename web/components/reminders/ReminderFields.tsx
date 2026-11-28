import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { formatDays } from "@/lib/reminders";

export type RuleDefaults = {
  enabled?: boolean;
  before_due_days?: number[];
  on_due_date?: boolean;
  first_after_due_days?: number;
  every_days?: number;
  max_reminders?: number;
};

const yesNo = (value: boolean | undefined) => (value === undefined ? "" : value ? "yes" : "no");

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="grid gap-1 text-sm font-medium">
      {label}
      {children}
    </label>
  );
}

// The schedule fields of one invoice or of a bulk change. A blank field means "use my setting".
export function ReminderFields({ defaults = {} }: { defaults?: RuleDefaults }) {
  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
      <Field label="Reminders">
        <Select name="enabled" defaultValue={yesNo(defaults.enabled)}>
          <option value="">Use my setting</option>
          <option value="yes">On</option>
          <option value="no">Off</option>
        </Select>
      </Field>
      <Field label="Days before the due date">
        <Input name="before_due_days" placeholder="7, 1" defaultValue={defaults.before_due_days ? formatDays(defaults.before_due_days) : ""} />
      </Field>
      <Field label="On the due date">
        <Select name="on_due_date" defaultValue={yesNo(defaults.on_due_date)}>
          <option value="">Use my setting</option>
          <option value="yes">Yes</option>
          <option value="no">No</option>
        </Select>
      </Field>
      <Field label="First one after the due date (days)">
        <Input name="first_after_due_days" inputMode="numeric" placeholder="3" defaultValue={defaults.first_after_due_days ?? ""} />
      </Field>
      <Field label="Then every (days)">
        <Input name="every_days" inputMode="numeric" placeholder="3" defaultValue={defaults.every_days ?? ""} />
      </Field>
      <Field label="At most (reminders)">
        <Input name="max_reminders" inputMode="numeric" placeholder="5" defaultValue={defaults.max_reminders ?? ""} />
      </Field>
    </div>
  );
}
