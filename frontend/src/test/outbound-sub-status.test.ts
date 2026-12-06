import { describe, expect, it } from 'vitest';

import { describeSubStatus } from '@/pages/xray/outbounds/outbounds-tab-helpers';

describe('describeSubStatus', () => {
  it('translates the lane note and calls a lone note a warning', () => {
    const got = describeSubStatus('[spray-lane-ignored] spray rules are applied only by…', 'Local');
    expect(got).toEqual({ text: 'Local', warningOnly: true });
  });

  it('keeps real errors next to the note and as errors', () => {
    const got = describeSubStatus('dropped 1 outbound(s): x; [spray-lane-ignored] en', 'Local');
    expect(got).toEqual({ text: 'dropped 1 outbound(s): x; Local', warningOnly: false });
  });

  it('leaves other text alone', () => {
    expect(describeSubStatus('http 500', 'Local')).toEqual({
      text: 'http 500',
      warningOnly: false,
    });
  });
});
