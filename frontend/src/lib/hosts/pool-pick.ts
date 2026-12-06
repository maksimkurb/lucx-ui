import { sha256 } from '@noble/hashes/sha2.js';

import { formatIPv4, formatIPv6, parseIPv4, parseIPv6 } from '@/lib/hosts/host-cidr';

// Port of internal/lucx/addrpool Pick: distinct ban units, every prefix at least once, the rest in
// proportion to prefix size. Same seed, same list as Go; the draw order below is part of that contract.
export interface PoolSpec {
  prefixes: string[];
  ban6: number;
  ban4: number;
  canonical6?: string;
  canonical4?: string;
}

const MAX_UNIT_BITS = 62;
const MASK64 = (1n << 64n) - 1n;
const MASK128 = (1n << 128n) - 1n;

// Drng mirrors the Go generator: blocks of SHA-256(seed || counter), read as four big-endian words.
class Drng {
  private ctr = 0n;
  private buf: bigint[] = [];
  private pos = 0;

  constructor(private readonly seed: bigint) {}

  u64(): bigint {
    if (this.pos === this.buf.length) {
      const input = new Uint8Array(16);
      const view = new DataView(input.buffer);
      view.setBigUint64(0, this.seed & MASK64);
      view.setBigUint64(8, this.ctr & MASK64);
      this.ctr++;
      const sum = sha256(input);
      const sv = new DataView(sum.buffer, sum.byteOffset, sum.byteLength);
      this.buf = [0, 8, 16, 24].map((o) => sv.getBigUint64(o));
      this.pos = 0;
    }
    return this.buf[this.pos++]!;
  }

  below(n: bigint): bigint {
    if (n === 0n) return 0n;
    const limit = MASK64 - (MASK64 % n);
    for (;;) {
      const v = this.u64();
      if (v < limit) return v % n;
    }
  }

  shuffle<T>(list: T[]): void {
    for (let i = list.length - 1; i > 0; i--) {
      const j = Number(this.below(BigInt(i + 1)));
      [list[i], list[j]] = [list[j]!, list[i]!];
    }
  }

  bits(n: number): bigint {
    if (n <= 0) return 0n;
    if (n <= 64) return this.u64() >> BigInt(64 - n);
    const hi = this.u64() >> BigInt(128 - n);
    return (hi << 64n) | this.u64();
  }
}

interface Net {
  v6: boolean;
  width: number;
  base: bigint;
  bits: number;
  unitLen: number;
  units: bigint;
  // Single-address units: offsets that are never handed out, ascending (network, gateway, broadcast, canonical).
  skipped: bigint[];
  canonical?: bigint;
}

function randomSeed(): bigint {
  const b = new Uint32Array(2);
  crypto.getRandomValues(b);
  return (BigInt(b[0]!) << 32n) | BigInt(b[1]!);
}

function parseNet(prefix: string, spec: PoolSpec): Net | null {
  const [addr, len] = prefix.split('/');
  const bits = Number(len);
  if (!addr || !Number.isInteger(bits)) return null;
  const v6 = addr.includes(':');
  const raw = v6 ? parseIPv6(addr) : parseIPv4(addr);
  if (raw === null) return null;
  const width = v6 ? 128 : 32;
  const unitLen = Math.max(bits, v6 ? spec.ban6 : spec.ban4);
  const hostBits = width - bits;
  const mask = ((1n << BigInt(width)) - 1n) ^ ((1n << BigInt(hostBits)) - 1n);
  const base = BigInt(raw) & mask;
  const shift = Math.min(unitLen - bits, MAX_UNIT_BITS);
  const canonText = v6 ? spec.canonical6 : spec.canonical4;
  const canonRaw = canonText ? (v6 ? parseIPv6(canonText) : parseIPv4(canonText)) : null;
  const canonical = canonRaw === null ? undefined : BigInt(canonRaw);
  const net: Net = {
    v6,
    width,
    base,
    bits,
    unitLen,
    units: 1n << BigInt(shift),
    skipped: [],
    canonical,
  };
  if (unitLen === width && hostBits >= 2 && hostBits <= MAX_UNIT_BITS) {
    const size = 1n << BigInt(hostBits);
    const skip = [0n];
    if (size >= 8n) skip.push(1n);
    if (!v6) skip.push(size - 1n);
    if (canonical !== undefined) {
      const off = canonical - base;
      if (off >= 0n && off < size && !skip.includes(off)) skip.push(off);
    }
    net.skipped = skip.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    net.units -= BigInt(skip.length);
  }
  return net;
}

function quotas(counts: bigint[], k: number): number[] {
  const q = counts.map(() => 0);
  if (k <= 0 || k < counts.length) return q;
  const rest = k - counts.length;
  q.fill(1);
  const capTotal = counts.reduce((a, c) => a + Number(c - 1n), 0);
  if (capTotal === 0 || rest === 0) return q;
  const fr: { i: number; f: number }[] = [];
  let given = 0;
  counts.forEach((c, i) => {
    const share = (rest * Number(c - 1n)) / capTotal;
    const add = Math.min(Math.floor(share), Number(c - 1n));
    q[i]! += add;
    given += add;
    fr.push({ i, f: share - Math.floor(share) });
  });
  fr.sort((a, b) => b.f - a.f);
  for (let left = rest - given; left > 0;) {
    let progressed = false;
    for (const { i } of fr) {
      if (left === 0) break;
      if (BigInt(q[i]!) < counts[i]!) {
        q[i]!++;
        left--;
        progressed = true;
      }
    }
    if (!progressed) break;
  }
  return q;
}

function distinctIndexes(r: Drng, count: bigint, q: number): bigint[] {
  const bq = BigInt(q);
  if (bq >= count) return Array.from({ length: Number(count) }, (_, i) => BigInt(i));
  if (count <= bq * 4n) {
    const perm = Array.from({ length: Number(count) }, (_, i) => BigInt(i));
    for (let i = 0; i < q; i++) {
      const j = i + Number(r.below(count - BigInt(i)));
      [perm[i], perm[j]] = [perm[j]!, perm[i]!];
    }
    return perm.slice(0, q);
  }
  const seen = new Set<bigint>();
  const out: bigint[] = [];
  while (out.length < q) {
    const v = r.below(count);
    if (!seen.has(v)) {
      seen.add(v);
      out.push(v);
    }
  }
  return out;
}

function skipOffset(idx: bigint, skipped: bigint[]): bigint {
  let off = idx;
  for (const r of skipped) if (r <= off) off++;
  return off;
}

function addrIn(net: Net, idx: bigint, r: Drng): string {
  const hostBits = net.width - net.unitLen;
  const text = (v: bigint) => (net.v6 ? formatIPv6(v & MASK128) : formatIPv4(Number(v)));
  if (net.skipped.length > 0) return text(net.base + skipOffset(idx, net.skipped));
  // Past MAX_UNIT_BITS units idx only names a block; the bits below it are drawn.
  const extra = net.v6 ? Math.max(net.unitLen - net.bits - MAX_UNIT_BITS, 0) : 0;
  let base = net.base + (idx << BigInt(hostBits + extra));
  if (extra > 0) base += r.bits(extra) << BigInt(hostBits);
  base &= MASK128;
  if (hostBits === 0) return text(base);
  for (;;) {
    let host: bigint;
    if (!net.v6) host = r.u64() & ((1n << BigInt(hostBits)) - 1n);
    else if (hostBits >= 64) {
      const hi = r.u64() & (MASK64 >> BigInt(128 - hostBits));
      const lo = r.u64();
      host = ((hostBits === 64 ? 0n : hi) << 64n) | lo;
    } else host = r.u64() & ((1n << BigInt(hostBits)) - 1n);
    const cand = (base + host) & MASK128;
    const last = (1n << BigInt(hostBits)) - 1n;
    const reserved = net.v6
      ? hostBits >= 3 && extra === 0 && (host === 0n || host === 1n)
      : hostBits >= 2 && (host === 0n || (host === 1n && hostBits >= 3) || host === last);
    if (cand === net.canonical || reserved) continue;
    return text(cand);
  }
}

// pickPoolAddresses returns n addresses; the seed makes the list reproducible (random when omitted).
export function pickPoolAddresses(
  spec: PoolSpec,
  n: number,
  seed: bigint = randomSeed(),
): string[] {
  const nets = spec.prefixes.map((p) => parseNet(p, spec)).filter((x): x is Net => x !== null);
  if (n <= 0 || nets.length === 0) return [];
  const r = new Drng(seed);
  const counts = nets.map((x) => x.units);
  const total = counts.reduce((a, b) => a + b, 0n);
  const k = BigInt(n) > total ? Number(total) : n;
  const order = nets.map((_, i) => i);
  const q = quotas(counts, k);
  if (k < nets.length) {
    r.shuffle(order);
    for (const i of order.slice(0, k)) q[i] = 1;
  }
  const perPrefix = nets.map((net, i) =>
    distinctIndexes(r, counts[i]!, q[i]!).map((idx) => ({ net, idx })),
  );
  const units: { net: Net; idx: bigint }[] = [];
  for (let round = 0; units.length < k; round++) {
    for (const list of perPrefix) if (round < list.length) units.push(list[round]!);
  }
  const out: string[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < n; i++) {
    const u = units[i % units.length]!;
    let a = '';
    for (let t = 0; t < 8; t++) {
      a = addrIn(u.net, u.idx, r);
      if (!seen.has(a)) break;
    }
    seen.add(a);
    out.push(a);
  }
  return out;
}
