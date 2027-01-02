// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import type { LaneClientLive, LanePacket } from '@/generated/types';

export type RequestPath = 'idle' | 'packet' | 'held';

// requestPath tells a client that picks an address per packet from one that stays on an address for
// a while: the first moves with nearly every request, the second a few times a minute.
export function requestPath(c: Pick<LaneClientLive, 'requests' | 'moves'>): RequestPath {
  if (c.requests === 0) return 'idle';
  return c.moves * 2 > c.requests - 1 && c.moves > 0 ? 'packet' : 'held';
}

// endpoint writes an address and port the way tools print them: IPv6 in brackets.
export function endpoint(addr: string, port: number): string {
  return addr.includes(':') ? `[${addr}]:${port}` : `${addr}:${port}`;
}

// requestHistory appends the server addresses requests moved to, oldest first, at most `keep`.
export function requestHistory(prev: string[], packets: LanePacket[], keep: number): string[] {
  const out = [...prev];
  for (const p of packets) {
    if (!p.reply && out[out.length - 1] !== p.server) out.push(p.server);
  }
  return out.slice(-keep);
}
