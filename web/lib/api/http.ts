import { ApiError, type ApiClient } from "./client";
import type {
  Account,
  ApiErrorBody,
  AuthStatus,
  Campaign,
  ChatMessage,
  Dashboard,
  Debtor,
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
  SentInvoice,
} from "./types";

type Options = {
  baseUrl: string;
  // Cookie header value to forward, for example "kerdos_session=...".
  getCookie?: () => Promise<string | undefined>;
  fetch?: typeof fetch;
};

type Query = Record<string, string | number | undefined>;
const enc = encodeURIComponent;

export function createHttpApi(opts: Options): ApiClient {
  const doFetch = opts.fetch ?? fetch;

  async function call<T>(
    method: "GET" | "POST" | "PATCH" | "PUT" | "DELETE",
    path: string,
    init: { query?: Query; body?: unknown; text?: boolean } = {},
  ): Promise<T> {
    const url = new URL(`${opts.baseUrl.replace(/\/+$/, "")}/api${path}`);
    for (const [key, value] of Object.entries(init.query ?? {})) {
      if (value !== undefined && value !== "") url.searchParams.set(key, String(value));
    }
    // The token header asks the backend to include the session token when it signs someone in,
    // so the web app can keep it in its own cookie.
    const headers = new Headers({ accept: "application/json", "x-kerdos-return-token": "1" });
    if (init.body !== undefined) headers.set("content-type", "application/json");
    const cookie = await opts.getCookie?.();
    if (cookie) headers.set("cookie", cookie);

    let res: Response;
    try {
      res = await doFetch(url, {
        method,
        headers,
        body: init.body === undefined ? undefined : JSON.stringify(init.body),
        cache: "no-store",
      });
    } catch {
      throw new ApiError(0, "unreachable", "The Kerdos backend is unreachable. Is it running?");
    }
    if (!res.ok) throw await toApiError(res);
    if (res.status === 204) return undefined as T;
    if (init.text) return (await res.text()) as T;
    return (await res.json()) as T;
  }

  return {
    getAuthStatus: () => call<AuthStatus>("GET", "/auth/status"),
    signUp: (input) => call<SignedIn>("POST", "/auth/signup", { body: input }),
    logIn: (email, password) => call<SignedIn>("POST", "/auth/login", { body: { email, password } }),
    logOut: () => call<void>("POST", "/auth/logout"),
    exchangeLoginCode: (code) => call<SignedIn>("POST", "/auth/exchange", { body: { code } }),
    getInvite: (token) => call<InviteInfo>("GET", `/auth/invites/${enc(token)}`),
    startGoogle: async (returnTo, invite) =>
      (await call<{ url: string }>("POST", "/auth/google/start", { body: { return_to: returnTo, invite } })).url,

    getMe: () => call<Account>("GET", "/me"),
    updateMe: (input) => call<Account>("PATCH", "/me", { body: input }),
    setTheme: (theme) => call<Account>("PUT", "/me/theme", { body: { theme } }),
    changePassword: (currentPassword, newPassword) =>
      call<void>("POST", "/me/password", { body: { current_password: currentPassword, new_password: newPassword } }),
    linkGoogle: async (returnTo) => (await call<{ url: string }>("POST", "/me/google/link", { body: { return_to: returnTo } })).url,
    unlinkGoogle: () => call<Account>("DELETE", "/me/google"),
    logOutEverywhere: () => call<void>("POST", "/auth/logout-everywhere"),

    getTeam: () => call<Team>("GET", "/team"),
    invite: (email, name) => call<{ invite: Invite; link: string }>("POST", "/team/invites", { body: { email, name } }),
    revokeInvite: (id) => call<void>("DELETE", `/team/invites/${enc(id)}`),
    removeMember: (id) => call<void>("DELETE", `/team/members/${enc(id)}`),

    getDashboard: () => call<Dashboard>("GET", "/dashboard"),

    openCampaign: (invoiceId) => call<{ campaign: Campaign; created: boolean }>("POST", `/invoices/${enc(invoiceId)}/campaign`),
    listCampaignChat: async (campaignId) =>
      (await call<{ messages: ChatMessage[] }>("GET", `/campaigns/${enc(campaignId)}/chat`)).messages,
    sendCampaignChat: async (campaignId, text) =>
      (await call<{ messages: ChatMessage[] }>("POST", `/campaigns/${enc(campaignId)}/chat`, { body: { text } })).messages,

    listInvoices: async (filter = {}) =>
      (await call<{ invoices: Invoice[] }>("GET", "/invoices", { query: filter })).invoices,
    remindInvoice: (id) => call<Message>("POST", `/invoices/${enc(id)}/remind`),
    cancelInvoice: (id) => call<Invoice>("POST", `/invoices/${enc(id)}/cancel`),
    createInvoice: (input) => call<SentInvoice>("POST", "/invoices", { body: input }),
    getInvoice: (id) => call<Invoice>("GET", `/invoices/${enc(id)}`),
    getInvoiceForm: (id) => call<InvoiceForm>("GET", `/invoices/${enc(id)}/form`),
    syncJinius: () => call<JiniusSyncResult>("POST", "/jinius/sync"),
    importFromJinius: () => call<JiniusImportResult>("POST", "/jinius/import"),
    sendAllToJinius: () => call<SendAllResult>("POST", "/jinius/send-all"),
    payBill: (id) => call<PayBillResult>("POST", `/invoices/${enc(id)}/pay-bill`),
    delayBill: (id) => call<Invoice>("POST", `/invoices/${enc(id)}/delay`),
    goLive: () => call<GoLiveResult>("POST", "/company/go-live"),
    listCounterparties: async () => (await call<{ counterparties: Counterparty[] }>("GET", "/counterparties")).counterparties,
    getCounterpartyTax: (id) => call<CounterpartyTax>("GET", `/counterparties/${enc(id)}/tax`),
    findJiniusEmail: (id) => call<{ email: string; note: string }>("POST", `/counterparties/${enc(id)}/jinius-email`),
    saveCounterpartyTax: (id, input) => call<CounterpartyTax>("PUT", `/counterparties/${enc(id)}/tax`, { body: input }),
    getStars: () => call<Stars>("GET", "/me/stars"),
    redeemStars: (kind) => call<Stars>("POST", "/me/stars/redeem", { body: { kind } }),
    getJinius: () => call<JiniusStatus>("GET", "/me/jinius"),
    connectJinius: (input) => call<JiniusStatus>("PUT", "/me/jinius", { body: input }),
    disconnectJinius: async () => {
      await call("DELETE", "/me/jinius");
    },
    getMyReminders: () => call<MyReminders>("GET", "/reminders/mine"),
    saveMyReminders: (settings) => call<MyReminderSettings>("PUT", "/reminders/mine", { body: settings }),
    saveReminderTemplate: async (wording) => {
      await call("PUT", "/reminders/templates", { body: wording });
    },
    resetReminderTemplate: async (kind, tone) => {
      await call("DELETE", "/reminders/templates", { query: { kind, tone } });
    },
    previewReminder: (subject, body) => call<ReminderPreview>("POST", "/reminders/preview", { body: { subject, body } }),
    sendTestReminder: async (subject, body) => {
      await call("POST", "/reminders/test", { body: { subject, body } });
    },
    getReminderSchedule: async () => (await call<{ reminders: ReminderRow[] }>("GET", "/reminders/schedule")).reminders,
    saveInvoiceReminder: async (id, rule) => {
      await call("PUT", `/invoices/${enc(id)}/reminders`, { body: rule });
    },
    resetInvoiceReminder: async (id) => {
      await call("DELETE", `/invoices/${enc(id)}/reminders`);
    },
    applyReminderRule: async (invoiceIds, rule) =>
      (await call<{ updated: number }>("POST", "/reminders/apply", { body: { invoice_ids: invoiceIds, rule } })).updated,
    getOptOut: (token) => call<OptOut>("GET", `/unsubscribe/${enc(token)}`),
    optOut: (token) => call<OptOut>("POST", `/unsubscribe/${enc(token)}`),
    listPaymentDeclarations: async () => (await call<{ declarations: PaymentDeclaration[] }>("GET", "/payment-declarations")).declarations,
    decidePaymentDeclaration: (id, decision) => call<PaymentDeclaration>("POST", `/payment-declarations/${enc(id)}/${decision}`),
    listPaymentSuggestions: async () => (await call<{ suggestions: PaymentSuggestion[] }>("GET", "/payment-suggestions")).suggestions,
    listDebtors: async () => (await call<{ debtors: Debtor[] }>("GET", "/debtors")).debtors,

    getForecast: (horizonDays) => call<Forecast>("GET", "/forecast", { query: { horizon: horizonDays } }),
    createOffer: () => call<Offer>("POST", "/financing/offers"),
    getOffer: (id) => call<Offer>("GET", `/financing/offers/${enc(id)}`),
    acceptOffer: (id) => call<{ offer: Offer; forecast: Forecast }>("POST", `/financing/offers/${enc(id)}/accept`),
    getEstimate: (historyMonths) => call<Estimate>("GET", "/estimate", { query: { months: historyMonths } }),

    listMessages: async (filter = {}) =>
      (await call<{ messages: Message[] }>("GET", "/messages", { query: filter })).messages,
    getReminderSettings: () => call<ReminderPolicy>("GET", "/reminders/settings"),

    getSheetsStatus: () => call<SheetsStatus>("GET", "/exports/sheets"),
    connectDrive: async (returnTo) =>
      (await call<{ url: string }>("POST", "/exports/sheets/connect", { body: { return_to: returnTo } })).url,
    disconnectDrive: () => call<void>("DELETE", "/exports/sheets/connect"),
    exportSheets: () => call<SheetsExport>("POST", "/exports/sheets"),
    getImportStatus: () => call<ImportStatus>("GET", "/imports/sheets"),
    createImportSheet: () => call<{ url: string; created: boolean }>("POST", "/imports/sheets/template"),
    previewImport: () => call<ImportResult>("POST", "/imports/sheets/preview"),
    applyImport: (previewToken) => call<ImportResult>("POST", "/imports/sheets/apply", { body: { preview_token: previewToken } }),

    previewCsv: (content) => call<ImportResult>("POST", "/imports/csv/preview", { body: { content } }),
    applyCsv: (content, previewToken) =>
      call<ImportResult>("POST", "/imports/csv/apply", { body: { content, preview_token: previewToken } }),
    getCsvTemplate: (kind) => call<string>("GET", "/imports/csv/template", { query: { kind }, text: true }),
  };
}

async function toApiError(res: Response): Promise<ApiError> {
  try {
    const body = (await res.json()) as Partial<ApiErrorBody>;
    if (body.error?.code && body.error.message) return new ApiError(res.status, body.error.code, body.error.message);
  } catch {
    // Not JSON: fall through to the generic error.
  }
  return new ApiError(res.status, "unexpected", `The backend returned ${res.status}.`);
}
