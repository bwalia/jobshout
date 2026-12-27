/** Ringing, made in the browser so there is no sound file to load. A page that
 *  has not been clicked yet may be kept silent; the call still shows. */
export function ring(kind: "incoming" | "ringback"): () => void {
  const ctx = new AudioContext();
  const volume = new GainNode(ctx, { gain: 0 });
  volume.connect(ctx.destination);
  const tones = (kind === "incoming" ? [660, 880] : [400, 450]).map((frequency) => {
    const o = new OscillatorNode(ctx, { frequency });
    o.connect(volume);
    o.start();
    return o;
  });
  const loud = kind === "incoming" ? 0.15 : 0.04;
  // Two short rings, then a rest, as a phone does.
  const beat = () => {
    if (ctx.state !== "running") return void ctx.resume();
    const t = ctx.currentTime;
    for (const [at, level] of [[0, loud], [0.4, 0], [0.6, loud], [1, 0]]) volume.gain.setValueAtTime(level, t + at);
  };
  void ctx.resume().then(beat, () => {});
  const timer = setInterval(beat, 3000);
  return () => {
    clearInterval(timer);
    tones.forEach((o) => o.stop());
    if (ctx.state !== "closed") void ctx.close();
  };
}
