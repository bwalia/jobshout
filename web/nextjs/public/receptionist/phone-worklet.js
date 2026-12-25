// A phone line in a browser: microphone in as 8 kHz mu-law, the receptionist's
// 8 kHz mu-law out. Filters either side of this node keep it to phone sound.
const RATE = 8000;

const DECODE = Float32Array.from({ length: 256 }, (_, code) => {
  const u = ~code & 255;
  const mag = ((((u & 15) << 3) + 132) << ((u >> 4) & 7)) - 132;
  return (u & 128 ? -mag : mag) / 32768;
});

function encode(x) {
  let v = Math.round(Math.max(-1, Math.min(1, x)) * 32635);
  const sign = v < 0 ? 128 : 0;
  v = Math.abs(v) + 132;
  const exp = 24 - Math.clz32(v);
  return ~(sign | (exp << 4) | ((v >> (exp + 3)) & 15)) & 255;
}

class Phone extends AudioWorkletProcessor {
  // tail: seconds the microphone stays shut after the receptionist stops, so
  // that it does not hear itself from the speakers. 0 leaves it open always.
  constructor({ processorOptions: { tail } }) {
    super();
    this.tail = tail;
    this.quietAt = 0;
    this.speaking = false;
    this.step = RATE / sampleRate;
    this.sum = this.count = this.inPos = 0;
    this.out = new Uint8Array(160); // 20 ms
    this.filled = 0;
    this.queue = [];
    this.at = 0; // sample in queue[0]
    this.outPos = 0;
    this.prev = this.next = 0;
    this.port.onmessage = ({ data }) => {
      if (data === "flush") {
        this.queue = [];
        this.at = 0;
      } else this.queue.push(new Uint8Array(data));
    };
  }

  take() {
    if (!this.queue.length) return 0;
    const v = DECODE[this.queue[0][this.at++]];
    if (this.at >= this.queue[0].length) {
      this.queue.shift();
      this.at = 0;
    }
    return v;
  }

  process([input], [output]) {
    const mic = input[0];
    const n = output[0].length;
    if (this.queue.length) this.quietAt = currentTime + Math.max(this.tail, 0.3);
    const speaking = currentTime < this.quietAt;
    if (speaking !== this.speaking) {
      this.speaking = speaking;
      this.port.postMessage(speaking);
    }
    const shut = speaking && this.tail > 0;
    for (let i = 0; i < n; i++) {
      // Silence is sent too: the line is dropped if sound stops.
      this.sum += mic && !shut ? mic[i] : 0;
      this.count++;
      this.inPos += this.step;
      if (this.inPos >= 1) {
        this.inPos -= 1;
        this.out[this.filled++] = encode(this.sum / this.count);
        this.sum = this.count = 0;
        if (this.filled === this.out.length) {
          this.port.postMessage(this.out.slice().buffer);
          this.filled = 0;
        }
      }
      this.outPos += this.step;
      if (this.outPos >= 1) {
        this.outPos -= 1;
        this.prev = this.next;
        this.next = this.take();
      }
      const v = this.prev + (this.next - this.prev) * this.outPos;
      for (const channel of output) channel[i] = v;
    }
    return true;
  }
}

registerProcessor("phone", Phone);
