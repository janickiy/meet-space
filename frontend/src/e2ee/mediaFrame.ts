// RFC 9605 sections 4 and 5.2. Our profile uses AES_128_GCM_SHA256_128,
// four independent sources per MLS leaf, E=4, and a fresh group on each
// membership change (epoch 1). The key never leaves the endpoints.
type Bytes = Uint8Array<ArrayBuffer>;

function concat(...parts: Uint8Array[]) {
  const result = new Uint8Array(parts.reduce((n, part) => n + part.length, 0));
  let offset = 0;
  for (const part of parts) {
    result.set(part, offset);
    offset += part.length;
  }
  return result;
}

function width(value: number) {
  return value < 8 ? 0 : Math.ceil((32 - Math.clz32(value)) / 8);
}

function header(kid: number, ctr: number) {
  if (
    !Number.isInteger(ctr) ||
    ctr < 0 ||
    ctr > 0xffffffff ||
    !Number.isInteger(kid) ||
    kid < 0 ||
    kid > 0xffff
  )
    throw new Error("SFrame counter or key ID out of range");
  const k = width(kid),
    c = width(ctr);
  const bytes = new Uint8Array(1 + k + c);
  bytes[0] = ((k ? 7 + k : kid) << 4) | (c ? 7 + c : ctr);
  for (let i = 0; i < k; ++i) bytes[k - i] = kid >>> (8 * i);
  for (let i = 0; i < c; ++i) bytes[k + c - i] = ctr >>> (8 * i);
  return bytes;
}

function parseHeader(frame: Bytes) {
  let offset = 1;
  function read(nibble: number, max: number) {
    if (nibble < 8) return nibble;
    const count = nibble - 7;
    if (count > max) throw new Error("Oversized SFrame header");
    let value = 0;
    for (let i = 0; i < count; ++i) value = value * 256 + frame[offset++];
    if (count !== width(value)) throw new Error("Non-canonical SFrame header");
    return value;
  }
  const kid = read(frame[0] >>> 4, 2),
    ctr = read(frame[0] & 15, 4);
  if (frame.length < offset + 16) throw new Error("Truncated SFrame");
  return { kid, ctr, offset };
}

export async function deriveFrameKey(base: Bytes, kid: number) {
  const hkdf = await crypto.subtle.importKey("raw", base, "HKDF", false, [
    "deriveBits",
  ]);
  const derive = (name: string, length: number) => {
    const suffix = new Uint8Array(10);
    // Eight-byte big-endian KID followed by the two-byte cipher suite ID.
    new DataView(suffix.buffer).setUint32(4, kid);
    suffix[9] = 4;
    return crypto.subtle.deriveBits(
      {
        name: "HKDF",
        hash: "SHA-256",
        salt: new Uint8Array(),
        info: concat(
          new TextEncoder().encode("SFrame 1.0 Secret " + name + " "),
          suffix,
        ),
      },
      hkdf,
      length,
    );
  };
  const [raw, salt] = await Promise.all([
    derive("key", 128),
    derive("salt", 96),
  ]);
  const key = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, [
    "encrypt",
    "decrypt",
  ]);
  new Uint8Array(raw).fill(0);
  const params = (ctr: number, head: Bytes, metadata: Bytes) => {
    const iv = new Uint8Array(salt.slice(0));
    const view = new DataView(iv.buffer);
    view.setUint32(8, view.getUint32(8) ^ ctr);
    return {
      name: "AES-GCM",
      iv,
      additionalData: concat(head, metadata),
      tagLength: 128,
    };
  };
  return {
    async seal(ctr: number, metadata: Bytes, plain: Bytes) {
      const head = header(kid, ctr);
      const cipher = await crypto.subtle.encrypt(
        params(ctr, head, metadata),
        key,
        plain,
      );
      return concat(head, new Uint8Array(cipher));
    },
    async open(ctr: number, metadata: Bytes, frame: Bytes, offset: number) {
      const plain = await crypto.subtle.decrypt(
        params(ctr, frame.subarray(0, offset), metadata),
        key,
        frame.subarray(offset),
      );
      return new Uint8Array(plain);
    },
  };
}

export class FrameSession {
  private base: Bytes;
  private members: number;
  private self: number;
  private stride: number;
  private keys = new Map<number, ReturnType<typeof deriveFrameKey>>();
  private counters = new Map<number, number>();

  constructor(base: Bytes, members: number, self: number) {
    if (
      base.length !== 16 ||
      !Number.isInteger(members) ||
      members < 1 ||
      members > 1024 ||
      !Number.isInteger(self) ||
      self < 0 ||
      self >= members
    )
      throw new Error("Invalid SFrame group");
    this.base = base;
    this.members = members;
    this.self = self;
    this.stride = 2 ** Math.ceil(Math.log2(members));
  }

  destroy() {
    this.base.fill(0);
    this.keys.clear();
  }

  private key(kid: number) {
    let key = this.keys.get(kid);
    if (!key) {
      key = deriveFrameKey(this.base, kid);
      this.keys.set(kid, key);
    }
    return key;
  }

  // The VP8 frame header and Opus TOC stay readable by the packetizer, and
  // are authenticated as supplemental metadata. Never pass an unsealed frame.
  async send(source: number, frame: Bytes, prefix: number) {
    if (
      !Number.isInteger(source) ||
      source < 0 ||
      source > 3 ||
      frame.length < prefix
    )
      throw new Error("Invalid SFrame source");
    const kid = (source * this.stride + this.self) * 16 + 1;
    const ctr = this.counters.get(kid) ?? 0;
    this.counters.set(kid, ctr + 1); // Reserve before awaiting, including on failure.
    const extra = frame.subarray(0, prefix);
    return concat(
      extra,
      await (await this.key(kid)).seal(ctr, extra, frame.subarray(prefix)),
    );
  }

  async receive(video: boolean, frame: Bytes, prefix: number) {
    const body = frame.subarray(prefix);
    const { kid, ctr, offset } = parseHeader(body);
    const source = Math.floor((kid >>> 4) / this.stride);
    const sender = (kid >>> 4) % this.stride;
    if (
      (kid & 15) !== 1 ||
      sender >= this.members ||
      sender === this.self ||
      source > 3 ||
      Boolean(source % 2) !== video
    )
      throw new Error("Unexpected SFrame key ID");
    if (ctr <= (this.counters.get(kid) ?? -1))
      throw new Error("Replayed SFrame");
    const extra = frame.subarray(0, prefix);
    const plain = await (await this.key(kid)).open(ctr, extra, body, offset);
    // Two receiver slots may be fed a duplicate while decryption is pending.
    if (ctr <= (this.counters.get(kid) ?? -1))
      throw new Error("Replayed SFrame");
    this.counters.set(kid, ctr);
    return concat(extra, plain);
  }
}
