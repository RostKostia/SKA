import type {
  Account,
  AuthStatus,
  Campaign,
  ChatMessage,
  Dashboard,
  Debtor,
  Direction,
  Estimate,
  Forecast,
  ImportResult,
  ImportStatus,
  Invoice,
  JiniusStatus,
  Stars,
  Message,
  MyReminderSettings,
  MyReminders,
  Offer,
  OptOut,
  PaymentDeclaration,
  PaymentSuggestion,
  Invite,
  InviteInfo,
  ReminderPolicy,
  ReminderPreview,
  ReminderRow,
  ReminderRule,
  SheetsExport,
  SheetsStatus,
  SignedIn,
  Team,
  Counterparty,
  CounterpartyTax,
  InvoiceForm,
  GoLiveResult,
  JiniusImportResult,
  SendAllResult,
  JiniusSyncResult,
  PayBillResult,
  NewInvoice,
  SentInvoice,
} from "./types";

// The Go backend's API (backend/README.md, "Endpoints"). Every backend call goes through this.
export interface ApiClient {
  // Signing in. These work without a session.
  getAuthStatus(): Promise<AuthStatus>;
  signUp(input: { name: string; email: string; password: string; invite?: string }): Promise<SignedIn>;
  logIn(email: string, password: string): Promise<SignedIn>;
  logOut(): Promise<void>;
  exchangeLoginCode(code: string): Promise<SignedIn>;
  getInvite(token: string): Promise<InviteInfo>;
  startGoogle(returnTo: string, invite?: string): Promise<string>;

  // The account page.
  getMe(): Promise<Account>;
  updateMe(input: { name?: string; email?: string; current_password?: string }): Promise<Account>;
  setTheme(theme: "light" | "dark" | "system"): Promise<Account>;
  changePassword(currentPassword: string, newPassword: string): Promise<void>;
  linkGoogle(returnTo: string): Promise<string>;
  unlinkGoogle(): Promise<Account>;
  logOutEverywhere(): Promise<void>;

  // The team (owner only).
  getTeam(): Promise<Team>;
  invite(email: string, name?: string): Promise<{ invite: Invite; link: string }>;
  revokeInvite(id: string): Promise<void>;
  removeMember(id: string): Promise<void>;

  getDashboard(): Promise<Dashboard>;

  openCampaign(invoiceId: string): Promise<{ campaign: Campaign; created: boolean }>;
  listCampaignChat(campaignId: string): Promise<ChatMessage[]>;
  sendCampaignChat(campaignId: string, text: string): Promise<ChatMessage[]>;

  listInvoices(filter?: { direction?: Direction; status?: string }): Promise<Invoice[]>;
  remindInvoice(id: string): Promise<Message>;
  cancelInvoice(id: string): Promise<Invoice>;
  createInvoice(input: NewInvoice): Promise<SentInvoice>;
  getInvoiceForm(id: string): Promise<InvoiceForm>;
  getInvoice(id: string): Promise<Invoice>;
  syncJinius(): Promise<JiniusSyncResult>;
  importFromJinius(): Promise<JiniusImportResult>;
  sendAllToJinius(): Promise<SendAllResult>;
  payBill(id: string): Promise<PayBillResult>;
  delayBill(id: string): Promise<Invoice>;
  goLive(): Promise<GoLiveResult>;
  listCounterparties(): Promise<Counterparty[]>;
  getCounterpartyTax(id: string): Promise<CounterpartyTax>;
  findJiniusEmail(id: string): Promise<{ email: string; note: string }>;
  saveCounterpartyTax(id: string, input: Partial<CounterpartyTax>): Promise<CounterpartyTax>;
  getStars(): Promise<Stars>;
  redeemStars(kind: "discount" | "transfer"): Promise<Stars>;
  getJinius(): Promise<JiniusStatus>;
  connectJinius(input: { environment: string; client_id: string; client_secret: string }): Promise<JiniusStatus>;
  disconnectJinius(): Promise<void>;
  getMyReminders(): Promise<MyReminders>;
  saveMyReminders(settings: Omit<MyReminderSettings, "custom">): Promise<MyReminderSettings>;
  saveReminderTemplate(wording: { kind: string; tone: string; subject: string; body: string }): Promise<void>;
  resetReminderTemplate(kind: string, tone: string): Promise<void>;
  previewReminder(subject: string, body: string): Promise<ReminderPreview>;
  sendTestReminder(subject: string, body: string): Promise<void>;
  getReminderSchedule(): Promise<ReminderRow[]>;
  saveInvoiceReminder(id: string, rule: ReminderRule): Promise<void>;
  resetInvoiceReminder(id: string): Promise<void>;
  applyReminderRule(invoiceIds: string[], rule: ReminderRule): Promise<number>;
  getOptOut(token: string): Promise<OptOut>;
  optOut(token: string): Promise<OptOut>;
  listPaymentDeclarations(): Promise<PaymentDeclaration[]>;
  decidePaymentDeclaration(id: string, decision: "accept" | "decline"): Promise<PaymentDeclaration>;
  listPaymentSuggestions(): Promise<PaymentSuggestion[]>;
  listDebtors(): Promise<Debtor[]>;

  getForecast(horizonDays?: number): Promise<Forecast>;
  createOffer(): Promise<Offer>;
  getOffer(id: string): Promise<Offer>;
  acceptOffer(id: string): Promise<{ offer: Offer; forecast: Forecast }>;
  getEstimate(historyMonths?: number): Promise<Estimate>;

  listMessages(filter?: { invoice_id?: string; kind?: string }): Promise<Message[]>;
  getReminderSettings(): Promise<ReminderPolicy>;

  // Google Sheets (owner only): one Google Drive connection for export and import.
  getSheetsStatus(): Promise<SheetsStatus>;
  connectDrive(returnTo: string): Promise<string>;
  disconnectDrive(): Promise<void>;
  exportSheets(): Promise<SheetsExport>;
  getImportStatus(): Promise<ImportStatus>;
  createImportSheet(): Promise<{ url: string; created: boolean }>;
  previewImport(): Promise<ImportResult>;
  applyImport(previewToken: string): Promise<ImportResult>;

  // Import from a CSV file (no Google needed). kind: clients, payments or cashflows.
  previewCsv(content: string): Promise<ImportResult>;
  applyCsv(content: string, previewToken: string): Promise<ImportResult>;
  getCsvTemplate(kind: string): Promise<string>;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}
