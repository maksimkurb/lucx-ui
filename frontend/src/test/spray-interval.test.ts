import { describe, expect, it } from 'vitest';

import { formatSprayInterval, parseSprayInterval } from '@/lib/spray-interval';

describe('spray interval text', () => {
  it('reads a single number and a range', () => {
    expect(parseSprayInterval('54')).toEqual({ min: 54, max: 0 });
    expect(parseSprayInterval('40-90')).toEqual({ min: 40, max: 90 });
    expect(parseSprayInterval(' 40 - 90 ')).toEqual({ min: 40, max: 90 });
    expect(parseSprayInterval('')).toEqual({ min: 0, max: 0 });
    expect(parseSprayInterval('60-60')).toEqual({ min: 60, max: 0 });
  });

  it('refuses text that is not an interval', () => {
    for (const bad of ['4', '90-40', 'abc', '40-', '-90', '40-90-100', '100000']) {
      expect(parseSprayInterval(bad)).toBeNull();
    }
  });

  it('writes back what it reads', () => {
    expect(formatSprayInterval(40, 90)).toBe('40-90');
    expect(formatSprayInterval(54, 0)).toBe('54');
    expect(formatSprayInterval(0, 0)).toBe('');
  });
});
