import { apiClient } from "@/lib/api/client";
import type {
  AlertChannel,
  Business,
  Call,
  CallDetail,
  Entry,
  EntryInput,
  Lead,
  PhoneNumber,
  Quote,
  QuoteInput,
  Setup,
  Transfer,
  TransferInput,
  UsageRow,
} from "@/lib/types/receptionist";

const ROOT = "/receptionist";
const at = (business: string, rest = "") => `${ROOT}/businesses/${business}${rest}`;

async function get<T>(url: string, params?: Record<string, string | undefined>): Promise<T> {
  return (await apiClient.get<T>(url, { params })).data;
}

export const listBusinesses = () => get<Business[]>(`${ROOT}/businesses`);
export const createBusiness = async (name: string) =>
  (await apiClient.post<Business>(`${ROOT}/businesses`, { name })).data;
/** Changes only the fields given. */
export const updateBusiness = async (id: string, patch: Partial<Business>) =>
  (await apiClient.put<Business>(at(id), patch)).data;
export const deleteBusiness = (id: string) => apiClient.delete(at(id));

export const getStatus = () => get<{ talk: boolean }>(`${ROOT}/status`);
/** Lets this browser start one spoken call, within 30 seconds. */
/** The secret part of the customer link; empty while there is none. */
export const getLink = async (b: string) => (await apiClient.get<{ link: string }>(at(b, "/link"))).data.link;
export const createLink = async (b: string) => (await apiClient.post<{ link: string }>(at(b, "/link"))).data.link;
export const deleteLink = (b: string) => apiClient.delete(at(b, "/link"));
export const getTalkTicket = async (b: string) => (await apiClient.post<{ ticket: string }>(at(b, "/talk"))).data.ticket;

export const getSetup = (b: string) => get<Setup>(at(b, "/setup"));
export const getUsage = async () => (await get<{ businesses: UsageRow[] }>(`${ROOT}/usage`)).businesses;

export const listNumbers = (b: string) => get<PhoneNumber[]>(at(b, "/numbers"));
export const addNumber = (b: string, n: { number: string; label: string }) => apiClient.post(at(b, "/numbers"), n);
export const deleteNumber = (b: string, id: string) => apiClient.delete(at(b, `/numbers/${id}`));

export const listTransfers = (b: string) => get<Transfer[]>(at(b, "/transfers"));
export const saveTransfer = (b: string, t: TransferInput, id?: string) =>
  id ? apiClient.put(at(b, `/transfers/${id}`), t) : apiClient.post(at(b, "/transfers"), t);
export const deleteTransfer = (b: string, id: string) => apiClient.delete(at(b, `/transfers/${id}`));

export const listEntries = (b: string) => get<Entry[]>(at(b, "/entries"));
export const saveEntry = (b: string, e: EntryInput, id?: string) =>
  id ? apiClient.put(at(b, `/entries/${id}`), e) : apiClient.post(at(b, "/entries"), e);
export const deleteEntry = (b: string, id: string) => apiClient.delete(at(b, `/entries/${id}`));

export const listQuotes = (b: string) => get<Quote[]>(at(b, "/quotes"));
export const saveQuote = (b: string, q: QuoteInput, id?: string) =>
  id ? apiClient.put(at(b, `/quotes/${id}`), q) : apiClient.post(at(b, "/quotes"), q);
export const deleteQuote = (b: string, id: string) => apiClient.delete(at(b, `/quotes/${id}`));

export const CALLS_PAGE = 25;
export const listCalls = (b: string, outcome: string, before?: string) =>
  get<Call[]>(at(b, "/calls"), { outcome: outcome || undefined, before, limit: String(CALLS_PAGE) });
export const getCall = (b: string, id: string) => get<CallDetail>(at(b, `/calls/${id}`));
export const deleteCall = (b: string, id: string) => apiClient.delete(at(b, `/calls/${id}`));

export const LEADS_MAX = 200;
export const listLeads = (b: string, status: string) =>
  get<Lead[]>(at(b, "/leads"), { status: status || undefined, limit: String(LEADS_MAX) });
export const getLead = (b: string, id: string) => get<{ lead: Lead; calls: Call[] }>(at(b, `/leads/${id}`));
export const updateLead = (b: string, id: string, patch: Partial<Pick<Lead, "name" | "email" | "status">>) =>
  apiClient.put(at(b, `/leads/${id}`), patch);
export const deleteLead = (b: string, id: string) => apiClient.delete(at(b, `/leads/${id}`));

/** The workspace's channels, without their secret addresses. */
export const listAlertChannels = () => get<AlertChannel[]>(`${ROOT}/alert-channels`);
export const addAlertChannel = async (c: { name: string; channel_type: string; webhook_url: string }) =>
  (
    await apiClient.post<{ id: string }>("/notifications", {
      ...c,
      // The API wants an event. This one is never published, so a channel added
      // for calls does not start getting task notifications too.
      events: ["receptionist.call"],
    })
  ).data;
export const testAlertChannel = (id: string) => apiClient.post(`/notifications/${id}/test`);
export const deleteAlertChannel = (id: string) => apiClient.delete(`/notifications/${id}`);
