import { apiClient } from "@/lib/api/client";

export interface Person {
  id: string;
  name: string;
  online: boolean;
  me?: boolean;
  /** Can be rung while JobShout is closed. */
  reachable?: boolean;
  /** A customer without an account: the name is what they typed, empty once deleted. */
  guest?: boolean;
}

export interface CallRecord {
  id: string;
  outgoing: boolean;
  with: Person;
  status: "ringing" | "connected" | "ended" | "missed" | "rejected";
  reason?: string;
  /** The AI answered when they did not. */
  ai: boolean;
  /** The AI put the caller through. */
  from_ai: boolean;
  started_at: string;
  answered_at?: string;
  ended_at?: string;
}

/** Lets this tab open its line once, within 30 seconds. */
export const getPhoneTicket = async () => (await apiClient.post<{ ticket: string }>("/phone/ticket")).data.ticket;
export const listPeople = async () => (await apiClient.get<Person[]>("/phone/people")).data;
export const listPhoneCalls = async () => (await apiClient.get<CallRecord[] | null>("/phone/calls")).data ?? [];
export const markToAI = (call: string) => apiClient.post(`/phone/calls/${call}/ai`);

/** What a browser needs to be rung while JobShout is closed. 404: not switched on. */
export const getPushKey = async () => (await apiClient.get<{ key: string }>("/phone/push")).data.key;
export const addPushBrowser = (b: PushSubscriptionJSON) => apiClient.post("/phone/push", b);
export const removePushBrowser = (endpoint: string) => apiClient.delete("/phone/push", { data: { endpoint } });

/** The business a customer link is for. No login: the link lets them in. */
export const getLinkedBusiness = async (link: string) =>
  (await apiClient.get<{ name: string }>(`/call-link/${encodeURIComponent(link)}`)).data;
export const getGuestTicket = async (link: string, name: string) =>
  (await apiClient.post<{ ticket: string }>(`/call-link/${encodeURIComponent(link)}`, { name })).data.ticket;
