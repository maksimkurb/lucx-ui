import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, screen, waitFor } from '@testing-library/react';

import type { LaneClientLive, LanePacket } from '@/generated/types';
import { requestHistory, requestPath } from '@/lib/spray-live';
import LiveTab from '@/pages/pools/LiveTab';
import { HttpUtil } from '@/utils';

import { renderWithProviders } from './test-utils';

const packet = (seq: number, over: Partial<LanePacket> = {}): LanePacket => ({
  seq,
  at: 1000 + seq,
  reply: false,
  client: 'a1',
  server: '2001:db8:1:210::9',
  serverPort: 24001,
  peer: '2001:db8:aa::1',
  peerPort: 50000,
  cell: 16,
  size: 100 + seq,
  ...over,
});

const client = (over: Partial<LaneClientLive> = {}): LaneClientLive => ({
  key: 'a1',
  name: 'router',
  reqRate: 550,
  repRate: 950,
  reqAddrs: 1000,
  repAddrs: 1024,
  peers: 16,
  peerList: ['2001:db8:aa::1'],
  requests: 300,
  moves: 298,
  replies: 400,
  same: 2,
  lastMoveAt: 1000,
  ...over,
});

function mockLive(clients: LaneClientLive[], packets: LanePacket[]) {
  const since: number[] = [];
  vi.spyOn(HttpUtil, 'get').mockImplementation((async (url: string, params?: { since: number }) => {
    if (url.endsWith('/inbound-lanes/list')) {
      return {
        success: true,
        obj: [
          { id: 3, inboundId: 1, lane: 'hop', enable: true },
          { id: 9, inboundId: 2, lane: 'spray', enable: true },
        ],
      };
    }
    if (url === '/panel/api/inbound-lanes/live/9') {
      const from = params?.since ?? 0;
      since.push(from);
      return {
        success: true,
        obj: {
          seq: 50,
          now: 41000,
          divisor: 8,
          windowSec: 60,
          cells: 256,
          prefixes: ['2001:db8:1:200::/56'],
          clients,
          packets: packets.filter((p) => p.seq > from),
        },
      };
    }
    return { success: true, obj: [] };
  }) as never);
  return since;
}

afterEach(() => vi.restoreAllMocks());

describe('live map', () => {
  it('shows the busiest client of the spray lane and only its packets', async () => {
    mockLive(
      [client({ key: 'x7', name: 'idle-box', requests: 0, replies: 0 }), client()],
      [
        packet(1),
        packet(2, { reply: true, server: '2001:db8:1:2ff::5' }),
        packet(3, { client: '', peer: '2001:db8:ff::7' }),
      ],
    );
    renderWithProviders(<LiveTab />);
    expect(await screen.findByText('550/s')).toBeTruthy();
    expect(screen.getByText('950/s')).toBeTruthy();
    expect(screen.getByText('0.5 %')).toBeTruthy();
    expect(screen.getByText('New for every packet')).toBeTruthy();
    expect(screen.getByText('[2001:db8:1:2ff::5]:24001')).toBeTruthy();
    expect(screen.queryByText('[2001:db8:ff::7]:50000')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Replies' }));
    expect(screen.queryByText('[2001:db8:1:2ff::5]:24001')).toBeNull();
  });

  it('asks for the packets after the last answer and stops while paused', async () => {
    const since = mockLive([client({ moves: 1 })], [packet(1)]);
    renderWithProviders(<LiveTab />);
    expect(await screen.findByText('Held for 40 s')).toBeTruthy();
    await waitFor(() => expect(since.slice(0, 2)).toEqual([0, 50]), { timeout: 3000 });
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    const before = since.length;
    await act(() => new Promise((r) => setTimeout(r, 1500)));
    expect(since.length).toBe(before);
  });
});

describe('spray live numbers', () => {
  it('tells an address per packet from a held one', () => {
    expect(requestPath({ requests: 0, moves: 0 })).toBe('idle');
    expect(requestPath({ requests: 1, moves: 0 })).toBe('held');
    expect(requestPath({ requests: 200, moves: 3 })).toBe('held');
    expect(requestPath({ requests: 200, moves: 197 })).toBe('packet');
  });

  it('keeps one history entry per move and ignores replies', () => {
    const at = (server: string, reply = false) => packet(1, { server, reply });
    expect(
      requestHistory(['a', 'b'], [at('b'), at('z', true), at('b'), at('c'), at('d'), at('d')], 3),
    ).toEqual(['b', 'c', 'd']);
  });
});
