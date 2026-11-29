// JSON shapes of the Go API (backend/internal/app). The endpoint table in backend/README.md is
// the contract. Money is integer cents; dates are "YYYY-MM-DD"; instants are RFC 3339.

export type Direction = "receivable" | "payable";
export type DisplayStatus =
  | "draft"
  | "sent"
  | "paid"
  | "cancelled"
  | "unpaid"
  | "overdue"
  | "partially_paid"
  | "financed";
export type Tone = "polite" | "firm" | "final";

export type User = { id: string; email: string; name: string; role: string };

// The signed-in user as the account and team pages show them. role "admin" is the owner.
export type Account = User & {
  has_password: boolean;
  google_linked: boolean;
  google_email?: string;
  created_at: string;
  last_login_at: string | null;
  theme: "light" | "dark" | "system";
};

// GET /api/auth/status. mode "dev": every request is the owner, there is no sign-in.
export type AuthStatus = { mode: "dev" | "accounts"; needs_setup: boolean; google: boolean; user: Account | null };

// What signing in returns: the session token is for the web app's own cookie.
export type SignedIn = { user: Account; token: string };

export type InviteInfo = { email: string; name?: string; company: string; invited_by?: string; expires_at: string };

export type Member = Account & { you: boolean };

export type Invite = {
  id: string;
  email: string;
  name?: string;
  role: string;
  invited_by?: string;
  created_at: string;
  expires_at: string;
  expired: boolean;
  email_message_id?: string;
  email_status?: "queued" | "sent" | "failed" | "cancelled";
  email_error?: string;
};

export type Team = { members: Member[]; invites: Invite[] };

export type Invoice = {
  id: string;
  number: string;
  direction: Direction;
  counterparty_id: string;
  counterparty_name: string;
  description: string;
  amount_cents: number;
  vat_cents: number;
  paid_cents: number;
  outstanding_cents: number;
  currency: string;
  issue_date: string;
  due_date: string;
  status: "draft" | "sent" | "paid" | "cancelled";
  display_status: DisplayStatus;
  days_overdue: number;
  is_financed: boolean;
  source: string;
  source_text: string | null;
  payment_link_url: string | null;
  pay_token?: string; // the client's pay page is /pay/{pay_token}
  sent_at: string | null;
  paid_at: string | null;
  // Its status on Jinius (WaitingApproval, Approved, Paid, Rejected, Voided, InReview), "email_only"
  // when the client isn't on Jinius, "" before it was sent.
  jinius_status: string;
  jinius_error?: string;
  // What its receiver would earn by paying today (an open receivable): 0 when overdue.
  stars_now: number;
};

// Jinius VAT categories ("taxPercentage"): Cyprus's rates and the zero / exempt categories.
export type TaxCode =
  | "NineteenPercent"
  | "NinePercent"
  | "FivePercent"
  | "ThreePercent"
  | "None"
  | "Exempted"
  | "ReverseCharge"
  | "ExportItem"
  | "EeaIntraCommunity"
  | "OutsideVatScope";

export type NewInvoiceLine = {
  description: string;
  quantity_milli: number;
  unit: "hour" | "day" | "item" | "service";
  unit_price_cents: number;
  tax_code: TaxCode;
};

export type NewInvoice = {
  counterparty_id?: string;
  counterparty_name?: string;
  lines: NewInvoiceLine[];
  exemption_reason?: string;
  due_date?: string; // YYYY-MM-DD; empty means the payment terms from today
  email?: string;
};

export type SentInvoice = Invoice & { email: Message | null };

export type Counterparty = { id: string; name: string; email: string; phone: string; aliases: string[] };

// The printed invoice: the same data as the PDF (Go field names).
export type FormParty = { Name: string; Address: string[] | null; VAT: string; TIC: string; RegNo: string; Email: string };
export type InvoiceForm = {
  Number: string;
  IssueDate: string;
  DueDate: string;
  Status: string;
  Currency: string;
  Seller: FormParty;
  Buyer: FormParty;
  Lines: { Description: string; Detail: string; Quantity: string; UnitPriceCents: number; VATLabel: string; NetCents: number; VATCents: number }[];
  VATRows: { Label: string; BaseCents: number; VATCents: number }[] | null;
  NetCents: number;
  VATCents: number;
  TotalCents: number;
  PaidCents: number;
  Notes: string[] | null;
  IBAN: string;
  PayURL: string;
  Reference: string;
  Terms: string[] | null;
};

// A client as a Jinius legal entity: two of VAT number, TIC and registration number are needed.
export type CounterpartyTax = {
  counterparty_id: string;
  name: string;
  vat_number: string;
  tax_id: string;
  reg_number: string;
  address: string;
  city: string;
  postcode: string;
  country_code: string;
  on_jinius: boolean | null;
  note?: string;
};

export type JiniusImportResult = {
  emails: number;
  provider: "jinius" | "mock";
  imported: number;
  linked: number;
  existing: number;
  skipped: number;
  errors: string[];
};

export type PayBillResult = {
  invoice: Invoice;
  balance_cents: number | null;
  jinius: "" | "paid" | "marked_paid" | "mock";
  jinius_status?: string;
  warning?: string;
  stars_earned: number;
  discount_cents: number;
};

export type SendAllResult = { sent: number; skipped: string[]; errors: string[] };
export type GoLiveResult = { removed: number; live: boolean };

export type JiniusSyncResult = { provider: "jinius" | "mock"; sent: number; updated: number; errors: string[]; at: string };

// A user's Jinius account. The client secret is never part of it: only a mask.
export type JiniusStatus = {
  connected: boolean;
  environment?: "integration" | "production";
  client_id?: string;
  secret_mask?: string;
  status?: "connected" | "failed";
  last_error?: string;
  connected_at?: string;
  last_checked_at?: string;
  legal_entity?: string;
  ready: boolean; // this server can store a Jinius secret
  production: boolean; // this server knows the production address
};

// A user's own reminder schedule. custom is false while these are only the starting values.
export type MyReminderSettings = {
  enabled: boolean;
  before_due_days: number[];
  on_due_date: boolean;
  first_after_due_days: number;
  every_days: number;
  max_reminders: number;
  timezone: string;
  quiet_from: string;
  quiet_to: string;
  custom: boolean;
};

// One reminder's wording, in {{placeholders}}. custom is false for the starting text.
export type ReminderWording = { kind: "upcoming" | "overdue"; tone: string; label: string; subject: string; body: string; custom: boolean };

export type MyReminders = { settings: MyReminderSettings; templates: ReminderWording[]; placeholders: string[] };

// A wording filled in with sample values. The html_ fields are escaped.
export type ReminderPreview = { subject: string; body: string; html_subject: string; html_body: string; unknown_placeholders: string[] };

// An invoice's own schedule and wording. A missing field means "use my setting".
export type ReminderRule = {
  enabled?: boolean;
  before_due_days?: number[];
  on_due_date?: boolean;
  first_after_due_days?: number;
  every_days?: number;
  max_reminders?: number;
  subject?: string;
  body?: string;
};

// One open invoice's reminder state, for the invoices table.
export type ReminderRow = {
  invoice_id: string;
  source: "invoice" | "you" | "company";
  summary: string;
  custom_text: boolean;
  next_date: string | null;
  next_kind?: "upcoming" | "overdue";
  stopped?: string;
  enabled: boolean;
  before_due_days: number[];
  on_due_date: boolean;
  first_after_due_days: number;
  every_days: number;
  max_reminders: number;
  subject?: string;
  body?: string;
};

// The opt-out page: whose reminders the link in an email controls.
export type OptOut = { client: string; company: string; opted_out: boolean };

// A client's "I paid", waiting for the issuer to accept or decline it. The invoice stays unpaid until then.
export type PaymentDeclaration = {
  id: string;
  invoice_id: string;
  invoice_number: string;
  client: string;
  amount_cents: number;
  declared_on: string;
  note?: string;
  status: "pending" | "accepted" | "declined";
  created_at: string;
};

// A credit on the bank statement that looks like an invoice's payment. A hint only: it never pays the invoice.
export type PaymentSuggestion = {
  id: string;
  invoice_id: string;
  invoice_number: string;
  client: string;
  amount_cents: number;
  booked_on: string;
};

export type Debtor = {
  counterparty_id: string;
  name: string;
  open_invoices: number;
  outstanding_cents: number;
  oldest_age_days: number;
  max_days_overdue: number;
  reminders_sent: number;
  last_tone: string | null;
  oldest_invoice_id: string;
};

export type ForecastPoint = { day: number; date: string; balance_cents: number };
export type ForecastEvent = {
  day: number;
  date: string;
  amount_cents: number;
  kind: "receivable" | "payable" | "cashflow";
  label: string;
  invoice_id: string | null;
  cashflow_id: string | null;
  category: string; // Income, a spending category, or Uncategorised
};
export type Shortfall = {
  first_negative_day: number;
  lowest_day: number;
  lowest_balance_cents: number;
  shortfall_cents: number;
};
export type Forecast = {
  today: string;
  horizon_days: number;
  start_balance_cents: number;
  points: ForecastPoint[];
  events: ForecastEvent[];
  shortfall: Shortfall | null;
  headline: string;
  method: string;
};

// The spending estimate (GET /api/estimate). Advice only: nothing else in the app reads it.
export type EstimateBandPoint = { day: number; date: string; low_cents: number; high_cents: number };
export type EstimateCost = {
  day: number;
  date: string;
  category: string;
  rhythm: "monthly" | "every_months" | "one_off";
  every_months: number | null;
  low_cents: number;
  high_cents: number;
  late: boolean;
  reason: string;
};
export type EstimateCovered = { date: string; category: string; covered_by: string };
export type Estimate = {
  status: "ready" | "collecting";
  history_months: number; // the window this estimate learned from
  history_options: number[]; // 6, 12, 18, 24
  months_have: number; // full months of bank history, at most 24
  months_needed: number;
  today: string;
  horizon_days: number;
  start_balance_cents: number;
  hard_points: ForecastPoint[];
  events: ForecastEvent[]; // the Forecast's known money in and out over all 90 days
  band: EstimateBandPoint[];
  costs: EstimateCost[];
  covered: EstimateCovered[];
  lowest: { date: string; low_cents: number; high_cents: number } | null;
  method: string;
};

export type Action = { type: "financing" | "remind"; label: string; amount_cents?: number; invoice_id?: string };

export type Dashboard = {
  company: string;
  today: string;
  clock_offset_days: number;
  demo: boolean;
  // Went live: sample invoices removed, mock invoices refused, demo tools off.
  live?: boolean;
  balance_cents: number | null;
  owed_cents: number;
  forecast: Forecast;
  debtors: Debtor[];
  actions: Action[];
};

export type Offer = {
  id: string;
  product: "invoice_financing" | "overdraft";
  amount_cents: number;
  fee_cents: number;
  repayment_date: string | null;
  status: string;
  provider: string;
  forecast_run_id: string;
  offered_at: string;
  invoices: { invoice_id: string; number: string; client: string; outstanding_cents: number }[];
  note: string;
};

// What the UI draws under a chat message. Other fields depend on the type.
export type ChatCard = {
  type: "invoice" | "reminder" | "warning" | "offer" | "financed" | "paid" | "need_details" | "suggestions" | "debtors" | "ok" | "payment_declared";
  offer_id?: string;
  amount_cents?: number;
  fee_cents?: number;
  shortfall_cents?: number;
  chips?: string[];
};

// One invoice's reminder campaign. It has exactly one chat of its own.
export type Campaign = { id: string; invoice_id: string; created_at: string };

export type ChatMessage = {
  id: string;
  role: "owner" | "assistant" | "system";
  text: string;
  intent?: string;
  card?: ChatCard | null;
  // Current state of the card's invoice, if the card has one.
  invoice?: Invoice | null;
  created_at: string;
};

export type Message = {
  id: string;
  kind: string;
  mode: "manual" | "automated";
  invoice_id?: string;
  invoice_number?: string;
  sequence?: number | null;
  tone?: string;
  recipient: string;
  subject: string;
  body: string;
  status: string;
  business_date: string;
  sent_at: string | null;
  provider?: string;
  error?: string;
  created_at: string;
};

export type Template = { id: string; kind: string; tone?: string; language: string; subject: string; body: string };
export type ReminderPolicy = {
  id: string;
  name: string;
  before_due_days: number[];
  first_after_due_days: number;
  every_days: number;
  tone_steps: string[];
  max_reminders: number | null;
  enabled: boolean;
  templates: Template[];
};

export type ApiErrorBody = { error: { code: string; message: string } };

// Google Sheets export and import (owner only). Both use one Google Drive connection.
export type SheetsStatus = {
  available: boolean; // the server is set up for it (Google and KERDOS_TOKEN_KEY)
  problem?: string;
  connected: boolean;
  google_email?: string;
  spreadsheet_url?: string;
  last_exported_at?: string;
};

export type SheetsExport = {
  spreadsheet_id: string;
  url: string;
  created: boolean;
  google_email?: string;
  exported_at: string;
  as_of: string;
  tabs: { title: string; rows: number }[];
};

export type ImportStatus = {
  available: boolean;
  problem?: string;
  connected: boolean;
  template_url?: string;
  last_imported_at?: string;
};

export type ImportTabSummary = {
  tab: string;
  missing?: boolean;
  add: number;
  update: number;
  unchanged: number;
  skip: number;
  errors: number;
};

export type ImportRow = { tab: string; row: number; action: "add" | "update" | "unchanged" | "skip" | "error"; message?: string };

export type ImportResult = {
  url: string;
  preview_token?: string;
  ready: boolean;
  applied: boolean;
  results_written: boolean;
  tabs: ImportTabSummary[];
  rows: ImportRow[];
};

// A user's stars: a bonus for paying an invoice early. History is the latest changes, newest first.
export type Stars = {
  balance: number;
  discounts_ready: number; // discounts bought and waiting for the next bill
  to_redeem: number; // stars a discount costs and a transfer needs at least
  discount_percent: number;
  discount_max_cents: number;
  next_discount: { percent: number; max_cents: number } | null; // the terms the next bill gets
  history: { kind: "earned" | "spent"; stars: number; invoice_number?: string; note?: string; at: string }[];
};
