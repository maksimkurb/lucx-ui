import { formatIPv4, formatIPv6, parseIPv4, parseIPv6 } from '@/lib/hosts/host-cidr';

// Frontend mirror of internal/lucx/addrpool Pick: distinct ban units, every prefix at least once,
// the rest in proportion to prefix size, a random interface id that skips ::, ::1 and the canonical.
export interface PoolSpec {
  prefixes: string[];
  ban6: number;
  ban4: number;
  canonical6?: string;
  canonical4?: string;
}

interface Net {
  v6: boolean;
  base: bigint;
  bits: number;
  unitLen: number;
  units: bigint;
  // IPv4 single-address units: offsets never handed out, and the canonical one if inside.
  reserved: bigint[];
  canonicalOffset?: bigint;
}

const MAX_UNIT_BITS = 62;

function parseNet(prefix: string, spec: PoolSpec): Net | null {
  const [addr, len] = prefix.split('/');
  const bits = Number(len);
  if (!addr || !Number.isInteger(bits)) return null;
  const v6 = addr.includes(':');
  const raw = v6 ? parseIPv6(addr) : parseIPv4(addr);
  if (raw === null) return null;
  const width = v6 ? 128 : 32;
  const ban = v6 ? spec.ban6 : spec.ban4;
  const unitLen = Math.max(bits, ban);
  const mask = ((1n << BigInt(width)) - 1n) ^ ((1n << BigInt(width - bits)) - 1n);
  const base = BigInt(raw) & mask;
  const shift = Math.min(unitLen - bits, MAX_UNIT_BITS);
  const net: Net = { v6, base, bits, unitLen, units: 1n << BigInt(shift), reserved: [] };
  if (!v6 && unitLen === 32 && bits < 31) {
    // Single addresses: never the network, the first host (the provider's gateway, unless the
    // prefix is below a /29) or the broadcast address, nor the canonical one. Same rule as the Go Pick.
    const size = 1n << BigInt(32 - bits);
    net.reserved = size >= 8n ? [0n, 1n, size - 1n] : [0n, size - 1n];
    net.units -= BigInt(net.reserved.length);
    const canon = spec.canonical4 ? parseIPv4(spec.canonical4) : null;
    if (canon !== null) {
      const off = BigInt(canon) - base;
      if (off >= 0n && off < size && !net.reserved.includes(off)) {
        net.canonicalOffset = off;
        net.units -= 1n;
      }
    }
  }
  return net;
}

function randomBelow(max: bigint, rand: () => number): bigint {
  if (max <= 1n) return 0n;
  let out = 0n;
  const bitsNeeded = max.toString(2).length + 16;
  for (let i = 0; i < bitsNeeded; i += 16) out = (out << 16n) | BigInt(Math.floor(rand() * 65536));
  return out % max;
}

function distinct(count: bigint, q: number, rand: () => number): bigint[] {
  if (BigInt(q) >= count) return Array.from({ length: Number(count) }, (_, i) => BigInt(i));
  const seen = new Set<bigint>();
  while (seen.size < q) seen.add(randomBelow(count, rand));
  return [...seen];
}

function quotas(counts: bigint[], k: number): number[] {
  const q = counts.map(() => 1);
  let rest = k - counts.length;
  const cap = counts.map((c) => Number(c - 1n));
  const capTotal = cap.reduce((a, b) => a + b, 0);
  if (rest <= 0 || capTotal === 0) return q;
  const fracs = cap.map((c, i) => {
    const share = (rest * c) / capTotal;
    const add = Math.min(Math.floor(share), c);
    q[i]! += add;
    return { i, f: share - Math.floor(share) };
  });
  rest -= q.reduce((a, b) => a + b, 0) - counts.length;
  fracs.sort((a, b) => b.f - a.f);
  while (rest > 0) {
    let progressed = false;
    for (const { i } of fracs) {
      if (rest > 0 && BigInt(q[i]!) < counts[i]!) {
        q[i]!++;
        rest--;
        progressed = true;
      }
    }
    if (!progressed) break;
  }
  return q;
}

function addrIn(net: Net, idx: bigint, spec: PoolSpec, rand: () => number): string {
  const width = net.v6 ? 128 : 32;
  const hostBits = width - net.unitLen;
  const base = net.base + (idx << BigInt(hostBits));
  const canonical = net.v6 ? spec.canonical6 : spec.canonical4;
  if (hostBits === 0 && net.reserved.length > 0) {
    let off = idx + BigInt(net.reserved.length === 3 ? 2 : 1);
    if (net.canonicalOffset !== undefined && off >= net.canonicalOffset) off += 1n;
    return formatIPv4(Number(net.base + off));
  }
  for (let tries = 0; tries < 64; tries++) {
    const host = hostBits === 0 ? 0n : randomBelow(1n << BigInt(hostBits), rand);
    const value = base + host;
    const text = net.v6 ? formatIPv6(value) : formatIPv4(Number(value));
    if (hostBits < 2) return text;
    const reserved = net.v6
      ? host === 0n || host === 1n
      : host === 0n || (host === 1n && hostBits >= 3) || host === (1n << BigInt(hostBits)) - 1n;
    if (!reserved && text !== canonical) return text;
  }
  return net.v6 ? formatIPv6(base + 2n) : formatIPv4(Number(base + 1n));
}

export function pickPoolAddresses(
  spec: PoolSpec,
  n: number,
  rand: () => number = Math.random,
): string[] {
  const nets = spec.prefixes.map((p) => parseNet(p, spec)).filter((x): x is Net => x !== null);
  if (n <= 0 || nets.length === 0) return [];
  const total = nets.reduce((a, b) => a + b.units, 0n);
  const k = total < BigInt(n) ? Number(total) : n;
  let q: number[];
  if (k < nets.length) {
    q = nets.map(() => 0);
    const order = nets.map((_, i) => i).sort(() => rand() - 0.5);
    for (const i of order.slice(0, k)) q[i] = 1;
  } else {
    q = quotas(
      nets.map((x) => x.units),
      k,
    );
  }
  const perPrefix = nets.map((net, i) =>
    distinct(net.units, q[i]!, rand).map((idx) => ({ net, idx })),
  );
  const units: { net: Net; idx: bigint }[] = [];
  for (let round = 0; units.length < k; round++) {
    for (const list of perPrefix) if (round < list.length) units.push(list[round]!);
  }
  const out: string[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < n; i++) {
    const u = units[i % units.length]!;
    let a = addrIn(u.net, u.idx, spec, rand);
    for (let t = 0; t < 8 && seen.has(a); t++) a = addrIn(u.net, u.idx, spec, rand);
    seen.add(a);
    out.push(a);
  }
  return out;
}
