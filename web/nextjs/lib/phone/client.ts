import axios from "axios";
import { API_BASE_URL } from "@/lib/api/client";
import { getGuestTicket, getPhoneTicket, markToAI } from "@/lib/api/phone";
import { getTalkTicket } from "@/lib/api/receptionist";
import { callReceptionist, MicError, type PhoneCall } from "@/lib/receptionist/phone";
import { ring } from "./ring";
import { patchCall, setPhone, usePhone } from "./store";

/** What passes between this tab and the server (server/internal/phone/hub.go). */
interface Message {
  type: string;
  call?: string;
  to?: string;
  with?: { id: string; name: string; guest?: boolean };
  status?: string;
  reason?: string;
  ai?: boolean;
  data?: { sdp?: RTCSessionDescriptionInit; ice?: RTCIceCandidateInit };
}

/** Added here once there is a TURN server, for calls between networks. */
const ICE_SERVERS: RTCIceServer[] = [];
/** Sound that has not started flowing by then will not. */
const CONNECT_TIMEOUT = 20_000;

const ENDED: Record<string, string> = {
  hung_up: "Call ended.",
  no_answer: "Missed: nobody answered.",
  offline: "Missed: they do not have JobShout open.",
  busy: "They are on another call.",
  cancelled: "Missed call.",
  dropped: "Call ended: the connection was lost.",
  elsewhere: "Answered in another tab.",
};

async function openMicrophone(): Promise<MediaStream> {
  // Browsers only offer the microphone on https and on localhost.
  if (!navigator.mediaDevices) throw new MicError("The microphone only works on https or on localhost.");
  try {
    return await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
    });
  } catch (e) {
    const name = e instanceof DOMException ? e.name : "";
    if (name === "NotAllowedError") throw new MicError("Allow the microphone for this page in your browser, then try again.");
    if (name === "NotFoundError") throw new MicError("No microphone was found.");
    throw new MicError("The microphone could not be opened. Another app may be using it.");
  }
}

/**
 * This tab's phone. One per page, started by PhoneDock: it keeps a line open to
 * the server, and during a call a direct connection to the other browser.
 */
class PhoneClient {
  private ws?: WebSocket;
  private running = 0;
  private retry?: ReturnType<typeof setTimeout>;
  private mic?: MediaStream;
  private pc?: RTCPeerConnection;
  private audio?: HTMLAudioElement;
  private waiting: RTCIceCandidateInit[] = [];
  private work: Promise<void> = Promise.resolve();
  private stopRing?: () => void;
  private slow?: ReturnType<typeof setTimeout>;
  private notice?: Notification;
  private ai?: { call?: PhoneCall; abort: AbortController };
  /** Set on a customer's page: they have no account, only a business's link. */
  private guest?: { link: string; name: string };
  /** Changes with every call, so late answers to an old one are dropped. */
  private turn = 0;

  // ── the line ──

  start() {
    void this.connect(++this.running, 1000);
  }

  stop() {
    this.running++;
    clearTimeout(this.retry);
    this.clear("");
    this.ws?.close();
    this.ws = undefined;
    this.guest = undefined;
    setPhone({ line: "off", note: "", ai: null });
  }

  private async connect(run: number, wait: number) {
    const again = () => {
      if (run !== this.running) return;
      setPhone({ line: "offline" });
      this.retry = setTimeout(() => void this.connect(run, Math.min(wait * 2, 30_000)), wait);
    };
    let ticket: string;
    try {
      ticket = await getPhoneTicket();
    } catch (e) {
      const status = axios.isAxiosError(e) ? e.response?.status : undefined;
      // Not switched on here, or not for this person: no phone, and no asking again.
      if (status === 404 || status === 403) {
        if (run === this.running) setPhone({ line: "off" });
      } else again();
      return;
    }
    if (run !== this.running) return;
    const ws = this.open(ticket);
    ws.onopen = () => {
      wait = 1000;
      setPhone({ line: "ready" });
    };
    ws.onclose = () => {
      if (run !== this.running) return;
      // The server ends a person's call with their line. The AI has its own.
      if (usePhone.getState().call && !this.ai) this.clear(ENDED.dropped);
      again();
    };
  }

  private open(ticket: string): WebSocket {
    const ws = new WebSocket(`${API_BASE_URL.replace(/^http/, "ws")}/api/v1/phone-line?ticket=${encodeURIComponent(ticket)}`);
    ws.onmessage = ({ data }: MessageEvent<string>) => this.hear(JSON.parse(data) as Message);
    this.ws = ws;
    return ws;
  }

  // ── a customer's page ──

  /** Calls the business's AI: the only one a customer's link can call. */
  async callAsGuest(link: string, name: string, business: string) {
    this.guest = { link, name };
    const ai = { id: "", name: business };
    setPhone({ ai });
    await this.callAI(ai);
  }

  /** The AI puts the customer through: a line for this one call. */
  private putThrough(ticket: string, business: string) {
    const ws = this.open(ticket);
    const ready = new Promise<void>((ok) => (ws.onopen = () => ok()));
    ws.onclose = () => {
      if (this.ws === ws) this.clear(ENDED.dropped);
    };
    void this.call({ id: "", name: business }, true, ready);
  }

  private say(m: Message) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(m));
  }

  // ── what people press ──

  /** fromAI: the AI Receptionist is putting this caller through. */
  async call(to: { id: string; name: string }, fromAI = false, ready?: Promise<void>) {
    if (usePhone.getState().call) return;
    const turn = ++this.turn;
    setPhone({ note: fromAI ? "The AI Receptionist is putting you through." : "", call: { id: "", name: to.name, phase: "calling", muted: false, fromAI } });
    if (!(await this.useMic(turn))) return;
    await ready;
    if (turn === this.turn) this.say({ type: "call", to: to.id || undefined, ai: fromAI });
  }

  async accept() {
    const call = usePhone.getState().call;
    if (call?.phase !== "incoming") return;
    this.quiet();
    patchCall({ phase: "connecting" });
    if (await this.useMic(this.turn)) this.say({ type: "accept", call: call.id });
    else this.say({ type: "reject", call: call.id });
  }

  reject() {
    const call = usePhone.getState().call;
    if (call?.phase !== "incoming") return;
    this.say({ type: "reject", call: call.id });
    this.clear("You rejected the call.");
  }

  hangUp() {
    const call = usePhone.getState().call;
    if (!call) return;
    // Before the server has named the call there is no id to end: closing the
    // line ends it, and the line comes back by itself.
    if (call.id) this.say({ type: "hangup", call: call.id });
    else if (!this.ai) this.ws?.close();
    this.clear("Call ended.");
  }

  mute() {
    const call = usePhone.getState().call;
    if (!call || !this.mic) return;
    this.mic.getAudioTracks().forEach((t) => (t.enabled = call.muted));
    patchCall({ muted: !call.muted });
  }

  /** The AI Receptionist, straight away or because nobody answered. */
  async callAI(business: { id: string; name: string }, missed?: { id: string; why: string }) {
    if (usePhone.getState().call) return;
    this.turn++;
    const abort = new AbortController();
    const mine: { call?: PhoneCall; abort: AbortController } = { abort };
    this.ai = mine;
    setPhone({
      note: missed ? `${missed.why} The AI Receptionist is answering.` : "",
      call: { id: "", name: `${business.name}: AI Receptionist`, phase: "ai-connecting", muted: false },
    });
    const guest = this.guest;
    const over = (note: string) => {
      if (this.ai !== mine) return;
      this.ai = undefined;
      this.clear(note);
    };
    try {
      mine.call = await callReceptionist(
        () => (guest ? getGuestTicket(guest.link, guest.name) : getTalkTicket(business.id)),
        false,
        {
          speaking: () => {
            const c = usePhone.getState().call;
            if (this.ai === mine && c?.phase === "ai-connecting") patchCall({ phase: "ai", since: Date.now() });
          },
          ended: (how, to, line) => {
            if (this.ai !== mine) return;
            over(
              how === "busy" ? "The AI Receptionist is on another call. Try again shortly."
              : how === "failed" || how === "dropped" ? "The AI Receptionist could not carry on with the call."
              : how === "transfer" && !to && !line ? "The AI could not put you through: nobody is available."
              : "Call ended."
            );
            if (line) this.putThrough(line, business.name);
            else if (to) void this.call({ id: to, name: "" }, true);
          },
        },
        abort.signal
      );
      if (missed && !guest) void markToAI(missed.id).catch(() => {});
    } catch (e) {
      if (abort.signal.aborted) return;
      const status = axios.isAxiosError(e) ? e.response?.status : undefined;
      over(
        e instanceof MicError ? e.message
        : guest && status === 429 ? "The line is busy. Please try again in a few minutes."
        : guest && status === 404 ? "This link no longer works. Please ask for a new one."
        : "The AI Receptionist could not be reached."
      );
    }
  }

  // ── what the server says ──

  private hear(m: Message) {
    const call = usePhone.getState().call;
    if (m.type === "incoming" && m.call && m.with) {
      if (call) return; // talking to the AI: it rings out, or another tab takes it
      this.turn++;
      setPhone({ note: "", call: { id: m.call, name: m.with.name, phase: "incoming", muted: false, fromAI: m.ai, guest: m.with.guest } });
      this.say({ type: "ringing", call: m.call });
      this.stopRing = ring("incoming");
      this.notify(m.with.name);
      return;
    }
    if (m.type === "calling" && m.call) {
      if (call?.phase === "calling" && !call.id) patchCall({ id: m.call, name: m.with?.name ?? call.name });
      else this.say({ type: "hangup", call: m.call });
      return;
    }
    if (m.type === "refused") {
      if (call?.phase === "calling" && !call.id) this.clear(`The call did not go through: ${m.reason}.`);
      return;
    }
    if (!call || !m.call || m.call !== call.id) return;
    const outgoing = call.phase === "calling" || call.phase === "ringing";
    if (m.type === "ringing" && call.phase === "calling") {
      patchCall({ phase: "ringing" });
      this.stopRing = ring("ringback");
    } else if (m.type === "accepted") {
      this.quiet();
      setPhone({ note: "" });
      patchCall({ phase: "connecting" });
      this.join(call.id, outgoing);
    } else if (m.type === "signal" && m.data) {
      const data = m.data;
      this.next(() => this.signal(call.id, data));
    } else if (m.type === "ended") {
      const why = this.guest && outgoing ? "Nobody could take the call."
        : m.status === "rejected" ? "Rejected." : ENDED[m.reason ?? ""] ?? "Call ended.";
      this.clear(call.phase === "incoming" && m.reason !== "elsewhere" ? `Missed call from ${call.name}.` : why);
      const ai = usePhone.getState().ai;
      if (outgoing && ai) void this.callAI(ai, { id: call.id, why });
    }
  }

  // ── the other browser ──

  private join(id: string, offer: boolean) {
    const pc = new RTCPeerConnection({ iceServers: ICE_SERVERS });
    this.pc = pc;
    const mic = this.mic!;
    mic.getTracks().forEach((t) => pc.addTrack(t, mic));
    pc.onicecandidate = ({ candidate }) => {
      if (candidate) this.say({ type: "signal", call: id, data: { ice: candidate.toJSON() } });
    };
    pc.ontrack = ({ streams }) => {
      this.audio = new Audio();
      this.audio.srcObject = streams[0];
      void this.audio.play().catch(() => {});
    };
    const failed = () => {
      if (this.pc !== pc) return;
      this.say({ type: "hangup", call: id });
      this.clear("The two browsers could not reach each other.");
    };
    this.slow = setTimeout(failed, CONNECT_TIMEOUT);
    pc.onconnectionstatechange = () => {
      if (this.pc !== pc) return;
      if (pc.connectionState === "failed") failed();
      if (pc.connectionState !== "connected") return;
      clearTimeout(this.slow);
      if (!usePhone.getState().call?.since) patchCall({ phase: "connected", since: Date.now() });
    };
    if (offer)
      this.next(async () => {
        await pc.setLocalDescription();
        this.say({ type: "signal", call: id, data: { sdp: pc.localDescription!.toJSON() } });
      });
  }

  private async signal(id: string, { sdp, ice }: NonNullable<Message["data"]>) {
    const pc = this.pc;
    if (!pc) return;
    if (ice) {
      if (pc.remoteDescription) await pc.addIceCandidate(ice);
      else this.waiting.push(ice);
      return;
    }
    if (!sdp) return;
    await pc.setRemoteDescription(sdp);
    for (const c of this.waiting.splice(0)) await pc.addIceCandidate(c);
    if (sdp.type === "offer") {
      await pc.setLocalDescription();
      this.say({ type: "signal", call: id, data: { sdp: pc.localDescription!.toJSON() } });
    }
  }

  /** One step at a time: an address must not overtake the offer it is for. */
  private next(step: () => Promise<void>) {
    const turn = this.turn;
    this.work = this.work.then(async () => {
      if (turn !== this.turn) return;
      // A step that fails leaves the call to CONNECT_TIMEOUT.
      await step().catch((e: unknown) => console.warn("phone: connecting", e));
    });
  }

  // ── small things ──

  /** False if there is no microphone, or the call was over before it opened. */
  private async useMic(turn: number): Promise<boolean> {
    let mic: MediaStream;
    try {
      mic = await openMicrophone();
    } catch (e) {
      if (turn === this.turn) this.clear(e instanceof MicError ? e.message : "The microphone could not be opened.");
      return false;
    }
    if (turn !== this.turn || !usePhone.getState().call) {
      mic.getTracks().forEach((t) => t.stop());
      return false;
    }
    this.mic = mic;
    return true;
  }

  private notify(name: string) {
    if (!document.hidden || typeof Notification === "undefined" || Notification.permission !== "granted") return;
    this.notice = new Notification(`${name} is calling`, { body: "Open JobShout to answer.", tag: "jobshout-call" });
    this.notice.onclick = () => window.focus();
  }

  private quiet() {
    this.stopRing?.();
    this.stopRing = undefined;
    this.notice?.close();
    this.notice = undefined;
  }

  /** Lets go of everything the call held. */
  private clear(note: string) {
    this.turn++;
    this.quiet();
    clearTimeout(this.slow);
    const pc = this.pc;
    this.pc = undefined;
    pc?.close();
    this.mic?.getTracks().forEach((t) => t.stop());
    this.mic = undefined;
    if (this.audio) this.audio.srcObject = null;
    this.audio = undefined;
    this.waiting = [];
    const ai = this.ai;
    this.ai = undefined;
    ai?.abort.abort();
    // A customer's line is for one call.
    if (this.guest) {
      const ws = this.ws;
      this.ws = undefined;
      ws?.close();
    }
    setPhone({ call: null, note });
  }
}

export const phone = new PhoneClient();
