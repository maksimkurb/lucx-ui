import { describe, expect, it } from 'vitest';

import { parseIPv6 } from '@/lib/hosts/host-cidr';
import { pickPoolAddresses } from '@/lib/hosts/pool-pick';

const spec = (prefixes: string[], ban6 = 64) => ({ prefixes, ban6, ban4: 32 });

function unit64(addr: string): bigint {
  return parseIPv6(addr)! >> 64n;
}

describe('pickPoolAddresses', () => {
  it('uses a different /64 for every address', () => {
    const got = pickPoolAddresses(spec(['2001:db8:1::/48']), 50);
    expect(new Set(got.map(unit64)).size).toBe(50);
    for (const a of got) expect(parseIPv6(a)! >> 80n).toBe(parseIPv6('2001:db8:1::')! >> 80n);
  });

  it('gives a tiny prefix exactly one address next to a huge one', () => {
    const got = pickPoolAddresses(spec(['2001:db8::/32', '2001:db9::/48']), 20);
    const inSmall = got.filter((a) => a.startsWith('2001:db9:'));
    expect(inSmall).toHaveLength(1);
    expect(got).toHaveLength(20);
  });

  it('repeats the unit of a single /64 but not the address', () => {
    const got = pickPoolAddresses(spec(['2001:db8:1:2::/64']), 8);
    expect(new Set(got).size).toBe(8);
  });

  it('never returns :: , ::1 or the canonical address', () => {
    const s = { ...spec(['2001:db8:1::/120']), canonical6: '2001:db8:1::1' };
    for (let i = 0; i < 40; i++) {
      for (const a of pickPoolAddresses(s, 5)) {
        expect(['2001:db8:1::', '2001:db8:1::1']).not.toContain(a);
      }
    }
  });

  it('draws IPv4 hosts without the network and broadcast address', () => {
    const s = { prefixes: ['198.51.100.0/24'], ban6: 64, ban4: 24, canonical4: '198.51.100.1' };
    for (let i = 0; i < 40; i++) {
      for (const a of pickPoolAddresses(s, 3)) {
        expect(['198.51.100.0', '198.51.100.255', '198.51.100.1']).not.toContain(a);
      }
    }
  });

  it('skips network, gateway, broadcast and canonical like the Go Pick', () => {
    for (const c of [
      { prefix: '198.51.100.0/28', canon: '198.51.100.2', last: '198.51.100.15' },
      { prefix: '198.51.100.0/28', canon: '198.51.100.1', last: '198.51.100.15' },
      { prefix: '198.51.100.0/29', canon: '', last: '198.51.100.7' },
    ]) {
      const s = { prefixes: [c.prefix], ban6: 64, ban4: 32, canonical4: c.canon || undefined };
      const bad = new Set(['198.51.100.0', '198.51.100.1', c.last, c.canon]);
      for (let i = 0; i < 100; i++) {
        for (const a of pickPoolAddresses(s, 6)) expect(bad.has(a)).toBe(false);
      }
    }
  });
});
