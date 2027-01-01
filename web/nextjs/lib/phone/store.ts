import { create } from "zustand";

/** calling: not ringing yet. connecting: accepted, sound not flowing yet.
 *  reconnecting: it was, and has stopped. */
export type Phase = "calling" | "ringing" | "incoming" | "connecting" | "connected" | "reconnecting" | "ai-connecting" | "ai";

export interface ActiveCall {
  /** Empty until the server has given it one, and for a call straight to the AI. */
  id: string;
  name: string;
  phase: Phase;
  muted: boolean;
  /** Put through by the AI Receptionist. */
  fromAI?: boolean;
  /** The caller is a customer without an account. */
  guest?: boolean;
  /** How the sound travels: between the browsers, or through our TURN server. */
  route?: "direct" | "relay";
  /** When people began to talk, in ms. */
  since?: number;
}

interface PhoneState {
  /** off: this person cannot use the phone here. offline: trying to connect. */
  line: "off" | "offline" | "ready";
  call: ActiveCall | null;
  /** How the last call ended. */
  note: string;
  /** The business whose AI answers when a person does not. Null is nobody. */
  ai: { id: string; name: string } | null;
}

export const usePhone = create<PhoneState>(() => ({ line: "off", call: null, note: "", ai: null }));

export const setPhone = (s: Partial<PhoneState>) => usePhone.setState(s);
export const patchCall = (p: Partial<ActiveCall>) =>
  usePhone.setState((s) => (s.call ? { call: { ...s.call, ...p } } : s));
