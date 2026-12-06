// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import { AwgOutboundFormModal } from '@/pages/xray/awg-outbounds/AwgOutboundFormModal';
import { AwgOutboundsTab } from '@/pages/xray/awg-outbounds/AwgOutboundsTab';
import type { AwgOutbound } from '@/schemas/awg-outbound';

import { renderWithProviders } from './test-utils';

afterEach(() => vi.restoreAllMocks());

const SETTINGS = JSON.stringify({
  privateKey: 'k',
  address: '10.9.0.5/32',
  publicKey: 'p',
  endpoint: '[2001:db8::1]:51820',
  listenPort: 51821,
});

function row(over: Partial<AwgOutbound> = {}): AwgOutbound {
  return {
    id: 5,
    tag: 'awgo-5',
    remark: '',
    enable: true,
    settings: SETTINGS,
    sprayProfileId: 0,
    sprayLaneUrl: '',
    sprayPick: '',
    sprayIntervalSec: 0,
    sprayIntervalMaxSec: 0,
    subscriptionId: 0,
    created_at: 0,
    updated_at: 0,
    ...over,
  };
}

function mockApi() {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: {} } as never);
  vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
  return post;
}

describe('AWG outbound lane URL', () => {
  it('sends the lane URL and pick, and no profile, when the outbound takes its lane from a subscription', async () => {
    const post = mockApi();
    renderWithProviders(
      <AwgOutboundFormModal
        open
        initial={row({ sprayProfileId: 3 })}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    );
    const url = await screen.findByLabelText('Lane URL from the subscription');
    fireEvent.change(url, { target: { value: 'https://d.example.com/sub/abc' } });
    fireEvent.click(screen.getByRole('button', { name: /save|ok/i }));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const [endpoint, body] = post.mock.calls.find(([u]) =>
      String(u).includes('/awg-outbounds/update/'),
    ) as [string, AwgOutbound];
    expect(endpoint).toBe('/panel/api/awg-outbounds/update/5');
    expect(body.sprayLaneUrl).toBe('https://d.example.com/sub/abc');
    expect(body.sprayProfileId).toBe(0);
  });

  it('hides the profile select and shows the pick while a lane URL is set', async () => {
    mockApi();
    renderWithProviders(
      <AwgOutboundFormModal
        open
        initial={row({ sprayLaneUrl: 'https://d.example.com/sub/abc/spray.json' })}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    );
    expect(await screen.findByLabelText('Path pick')).toBeTruthy();
    expect(screen.queryByLabelText('Address pool profile')).toBeNull();
  });

  it('shows the fetch state and the last error in the list', async () => {
    vi.spyOn(HttpUtil, 'get').mockImplementation((async (url: string) => {
      if (String(url).endsWith('/awg-outbounds/list')) {
        return {
          success: true,
          obj: [
            {
              ...row({ sprayLaneUrl: 'https://d.example.com/sub/abc/spray.json' }),
              status: 'down (fallback to default route active — WARNING)',
              sprayLane: {
                fetchedAt: 1700000000,
                checkedAt: 1700000100,
                lane: 'spray',
                epoch: 4,
                listenPort: 51821,
                endpointReplacedBy: '[2001:db8::1]:51820',
                error: 'listen port 51821 is already used',
              },
            },
          ],
        };
      }
      return { success: true, obj: [] };
    }) as never);
    renderWithProviders(<AwgOutboundsTab />);
    expect(await screen.findByText('listen port 51821 is already used')).toBeTruthy();
    expect(screen.getByText(/Spray/)).toBeTruthy();
    expect(screen.getByText(/Endpoint replaced by the pool main address/)).toBeTruthy();
  });
});
