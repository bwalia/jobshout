import { API_BASE_URL } from "@/lib/api/client";

export type CallEnd = "done" | "transfer" | "busy" | "failed" | "dropped";

export interface PhoneCall {
  hangUp: () => void;
  pressZero: () => void;
}

/** What to tell someone whose microphone could not be used. */
export class MicError extends Error {}

async function microphone(): Promise<MediaStream> {
  // Browsers only offer the microphone on https and on localhost.
  if (!navigator.mediaDevices) throw new MicError("The microphone only works on https or on localhost.");
  try {
    return await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
    });
  } catch (e) {
    const name = e instanceof DOMException ? e.name : "";
    if (name === "NotAllowedError") throw new MicError("Allow the microphone for this page in your browser, then try again.");
    if (name === "NotFoundError") throw new MicError("No microphone was found.");
    throw new MicError("The microphone could not be opened. Another app may be using it.");
  }
}

/**
 * Calls the receptionist with this computer's microphone and speakers. On a
 * transfer to someone in JobShout, ended says who to ring (to), or gives a
 * customer without an account a line on which to ring them (line).
 */
export async function callReceptionist(
  getTicket: () => Promise<string>,
  headphones: boolean,
  on: { speaking: (receptionist: boolean) => void; ended: (how: CallEnd, to?: string, line?: string) => void },
  signal: AbortSignal
): Promise<PhoneCall> {
  const mic = await microphone();
  const ctx = new AudioContext();
  let ws: WebSocket | undefined;
  let over = false;
  const close = () => {
    over = true;
    ws?.close();
    mic.getTracks().forEach((t) => t.stop());
    if (ctx.state !== "closed") void ctx.close();
  };
  signal.addEventListener("abort", close);
  try {
    signal.throwIfAborted();
    await ctx.audioWorklet.addModule("/receptionist/phone-worklet.js");
    await ctx.resume();
    const ticket = await getTicket();
    signal.throwIfAborted();

    const phone = new AudioWorkletNode(ctx, "phone", {
      outputChannelCount: [1],
      // Echo cancelling alone is not enough: from speakers the receptionist
      // hears itself, stops, and answers its own words.
      processorOptions: { tail: headphones ? 0 : 0.4 + (ctx.outputLatency || 0.1) },
    });
    const lowpass = () => new BiquadFilterNode(ctx, { type: "lowpass", frequency: 3400 });
    const [in1, in2, out1, out2] = [lowpass(), lowpass(), lowpass(), lowpass()];
    ctx.createMediaStreamSource(mic).connect(in1).connect(in2).connect(phone).connect(out1).connect(out2).connect(ctx.destination);

    const socket = new WebSocket(`${API_BASE_URL.replace(/^http/, "ws")}/api/v1/receptionist-voice/talk?ticket=${encodeURIComponent(ticket)}`);
    ws = socket;
    socket.binaryType = "arraybuffer";
    phone.port.onmessage = ({ data }: MessageEvent<ArrayBuffer | boolean>) => {
      if (typeof data === "boolean") on.speaking(data);
      else if (socket.readyState === WebSocket.OPEN) socket.send(data);
    };
    const end = (how: CallEnd, to?: string, line?: string) => {
      if (over) return;
      over = true;
      // The last word may still be playing.
      setTimeout(close, 600);
      on.ended(how, to, line);
    };
    socket.onmessage = ({ data }: MessageEvent<ArrayBuffer | string>) => {
      if (typeof data !== "string") {
        phone.port.postMessage(data, [data]);
        return;
      }
      const m = JSON.parse(data) as { command?: string; event?: string; outcome?: CallEnd; to?: string; line?: string };
      if (m.command === "FLUSH_MEDIA") phone.port.postMessage("flush");
      if (m.event === "ended") end(m.outcome ?? "failed", m.to, m.line);
    };
    socket.onclose = () => end("dropped");
    return {
      hangUp: close,
      pressZero: () => {
        if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ event: "DTMF_END", digit: "0" }));
      },
    };
  } catch (e) {
    close();
    throw e;
  }
}
