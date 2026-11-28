import type {
  Account,
  AuthStatus,
  Dashboard,
  Debtor,
  Forecast,
  ImportStatus,
  Invoice,
  JiniusStatus,
  MyReminders,
  SheetsStatus,
  Team,
} from "@/lib/api/types";

// A stand-in for the Go backend, for the page smoke tests: the real HTTP client talks to this
// `fetch`, so the JSON shapes below are the API's contract (lib/api/types.ts) and nothing leaves
// the machine. Each page's test renders the page against these answers.

const today = "2026-11-28";

export const owner: Account = {
  id: "u1",
  email: "owner@example.com",
  name: "Andreas Kostas",
  role: "admin",
  has_password: true,
  google_linked: false,
  created_at: "2026-11-01T09:00:00Z",
  last_login_at: "2026-11-28T08:00:00Z",
  theme: "system",
};

export const invoice: Invoice = {
  id: "inv1",
  number: "KRD-2026-0004",
  direction: "receivable",
  counterparty_id: "c1",
  counterparty_name: "Cyprus Insurance",
  description: "Consulting, November",
  amount_cents: 60000,
  vat_cents: 9600,
  paid_cents: 0,
  outstanding_cents: 60000,
  currency: "EUR",
  issue_date: "2026-10-01",
  due_date: "2026-11-01",
  status: "sent",
  display_status: "overdue",
  days_overdue: 27,
  is_financed: false,
  source: "chat",
  source_text: null,
  payment_link_url: "http://front/pay/inv1",
  sent_at: "2026-10-01T10:00:00Z",
  paid_at: null,
};

const forecast: Forecast = {
  today,
  horizon_days: 30,
  start_balance_cents: 500000,
  points: [0, 10, 20, 30].map((day, i) => ({ day, date: `2026-12-${String(i * 3 + 1).padStart(2, "0")}`, balance_cents: 500000 - i * 90000 })),
  events: [{ day: 12, date: "2026-12-10", amount_cents: -120000, kind: "payable", label: "Rent", invoice_id: null, cashflow_id: null }],
  shortfall: null,
  headline: "Your balance stays positive for the next 30 days.",
  method: "Open invoices on their due dates plus recurring cash flows.",
};

const debtor: Debtor = {
  counterparty_id: "c1",
  name: "Cyprus Insurance",
  open_invoices: 1,
  outstanding_cents: 60000,
  oldest_age_days: 58,
  max_days_overdue: 27,
  reminders_sent: 1,
  last_tone: "polite",
  oldest_invoice_id: "inv1",
};

const dashboard: Dashboard = {
  company: "Demo Café Ltd",
  today,
  clock_offset_days: 0,
  demo: true,
  balance_cents: 500000,
  owed_cents: 60000,
  forecast,
  debtors: [debtor],
  actions: [{ type: "remind", label: "Remind Cyprus Insurance", invoice_id: "inv1" }],
};

const reminders: MyReminders = {
  settings: {
    enabled: true,
    before_due_days: [3],
    on_due_date: true,
    first_after_due_days: 1,
    every_days: 7,
    max_reminders: 3,
    timezone: "Asia/Nicosia",
    quiet_from: "20:00",
    quiet_to: "08:00",
    custom: false,
  },
  templates: [
    { kind: "upcoming", tone: "polite", label: "Before the due date", subject: "Invoice {{invoiceNumber}} is due soon", body: "Hello {{clientName}},", custom: false },
    { kind: "overdue", tone: "firm", label: "Overdue", subject: "Payment needed: {{invoiceNumber}}", body: "Hello {{clientName}},", custom: false },
  ],
  placeholders: ["clientName", "invoiceNumber"],
};

const team: Team = {
  members: [{ ...owner, you: true }],
  invites: [],
};

const authStatus: AuthStatus = { mode: "accounts", needs_setup: false, google: false, user: null };
const sheets: SheetsStatus = { available: false, problem: "Not set up", connected: false };
const imports: ImportStatus = { available: false, problem: "Not set up", connected: false };
const jinius: JiniusStatus = { connected: false, ready: false, production: false };

const answers: Record<string, unknown> = {
  "GET /api/dashboard": dashboard,
  "GET /api/invoices": { invoices: [invoice] },
  "GET /api/debtors": { debtors: [debtor] },
  "GET /api/forecast": forecast,
  "GET /api/reminders/mine": reminders,
  "GET /api/reminders/schedule": { reminders: [] },
  "GET /api/messages": { messages: [] },
  "GET /api/payment-declarations": { declarations: [] },
  "GET /api/payment-suggestions": { suggestions: [] },
  "GET /api/team": team,
  "GET /api/me": owner,
  "GET /api/me/jinius": jinius,
  "GET /api/auth/status": authStatus,
  "GET /api/exports/sheets": sheets,
  "GET /api/imports/sheets": imports,
  "GET /api/campaigns/camp1/chat": {
    messages: [{ id: "m1", role: "assistant", text: "I reminded Cyprus Insurance about KRD-2026-0004.", created_at: "2026-11-28T09:00:00Z" }],
  },
};

export async function fakeFetch(input: URL | RequestInfo, init?: RequestInit): Promise<Response> {
  const url = new URL(input instanceof Request ? input.url : String(input));
  const key = `${init?.method ?? "GET"} ${url.pathname}`;
  if (!(key in answers)) return Response.json({ error: { code: "not_faked", message: `${key} is not faked` } }, { status: 404 });
  return Response.json(answers[key]);
}
