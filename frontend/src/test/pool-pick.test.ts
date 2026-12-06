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

// The same lists as goldenCases in internal/lucx/addrpool/pick_test.go: Go and TS must agree.
describe('pickPoolAddresses matches the Go Pick for a seed', () => {
  const single = {
    prefixes: ['2001:db8:1::/124'],
    ban6: 128,
    ban4: 32,
    canonical6: '2001:db8:1::5',
  };
  const mixed = {
    prefixes: ['2001:db8::/40', '2001:db9::/52', '198.51.100.0/24'],
    ban6: 56,
    ban4: 29,
  };
  it.each([
    [
      '/60 of a /48',
      spec(['2001:db8:1::/48'], 60),
      4,
      12345n,
      [
        '2001:db8:1:f0cc:f9c9:efdf:42a:130a',
        '2001:db8:1:7db2:eeb:f66d:e534:eedf',
        '2001:db8:1:c7de:eab5:9b11:3269:7826',
        '2001:db8:1:3a4b:bd8d:8c7a:1cc7:11fb',
      ],
    ],
    [
      '/29 of a /24',
      { prefixes: ['198.51.100.0/24'], ban6: 64, ban4: 29 },
      4,
      12345n,
      ['198.51.100.100', '198.51.100.218', '198.51.100.234', '198.51.100.38'],
    ],
    [
      '/128 with a canonical',
      single,
      5,
      7n,
      ['2001:db8:1::a', '2001:db8:1::f', '2001:db8:1::c', '2001:db8:1::d', '2001:db8:1::7'],
    ],
    [
      'mixed prefixes',
      mixed,
      6,
      99n,
      [
        '2001:db8:75:f1fe:f3a5:6727:e5d4:b9c9',
        '2001:db9:0:c90:18ec:6013:603a:1680',
        '198.51.100.122',
        '2001:db8:c0:6740:141:a2d:40c2:6f5b',
        '2001:db8:ec:b712:1f01:5ae2:62cc:d4c9',
        '2001:db8:a0:eb08:2736:c34d:a8b6:da6',
      ],
    ],
  ])('%s', (_name, s, n, seed, want) => {
    expect(pickPoolAddresses(s, n, seed)).toEqual(want);
  });

  it('is reproducible for a seed and differs between seeds', () => {
    const s = spec(['2001:db8:1::/48'], 62);
    expect(pickPoolAddresses(s, 6, 1n)).toEqual(pickPoolAddresses(s, 6, 1n));
    expect(pickPoolAddresses(s, 6, 1n)).not.toEqual(pickPoolAddresses(s, 6, 2n));
  });

  it('keeps single-address units apart and off the reserved addresses', () => {
    for (let seed = 0n; seed < 30n; seed++) {
      const got = pickPoolAddresses(single, 13, seed);
      expect(new Set(got).size).toBe(13);
      for (const a of ['2001:db8:1::', '2001:db8:1::1', '2001:db8:1::5']) {
        expect(got).not.toContain(a);
      }
    }
  });
});
