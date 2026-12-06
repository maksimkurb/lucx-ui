// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import { PoolsTab, TunnelsTab } from '@/pages/pools/tabs';
import RulesTab from '@/pages/pools/RulesTab';

import { renderWithProviders } from './test-utils';

const pool = {
  id: 4,
  name: 'he-main',
  items: [
    { source: 'static', prefix: '2001:db8:1::/48' },
    { source: 'tunnel', tunnelId: 2 },
  ],
  ban6: 64,
  ban4: 32,
  canonical6: '2001:db8:1::1',
  canonical4: '',
  createdAt: 0,
  updatedAt: 0,
};

afterEach(() => vi.restoreAllMocks());

function mockApi(overrides: Record<string, unknown> = {}) {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: {} } as never);
  vi.spyOn(HttpUtil, 'get').mockImplementation((async (url: string) => {
    if (url in overrides) return { success: true, obj: overrides[url] };
    return { success: true, obj: [] };
  }) as never);
  return post;
}

describe('address pool UI', () => {
  it('lists pools with their prefixes and tunnel members', async () => {
    mockApi({ '/panel/api/address-pools/list': [pool] });
    renderWithProviders(<PoolsTab />);
    expect(await screen.findByText('he-main')).toBeTruthy();
    expect(screen.getByText('2001:db8:1::/48, tunnel:2')).toBeTruthy();
  });

  it('saves a pool with items split into static prefixes and tunnel references', async () => {
    const post = mockApi({ '/panel/api/address-pools/list': [pool] });
    renderWithProviders(<PoolsTab />);
    fireEvent.click(await screen.findByText('Edit'));
    fireEvent.click(await screen.findByText('Save'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const [url, body] = post.mock.calls[0] as [string, { items: unknown[]; ban6: number }];
    expect(url).toBe('/panel/api/address-pools/update/4');
    expect(body.items).toEqual([
      { source: 'static', prefix: '2001:db8:1::/48' },
      { source: 'tunnel', tunnelId: 2 },
    ]);
    expect(body.ban6).toBe(64);
  });

  it('shows the tunnel state from the status endpoint', async () => {
    mockApi({
      '/panel/api/ip6tunnels/list': [
        { id: 1, name: 'broker', type: 'sit', remote: '203.0.113.9', prefixes: [], enable: true },
      ],
      '/panel/api/ip6tunnels/status': { '1': { state: 'error', detail: 'no reply', since: '' } },
    });
    renderWithProviders(<TunnelsTab />);
    expect(await screen.findByText('broker')).toBeTruthy();
    expect(await screen.findByTitle('no reply')).toBeTruthy();
  });

  it('asks for rules of the chosen lane and offers each file for download', async () => {
    const post = mockApi({
      '/panel/api/inbound-lanes/list': [{ id: 9, inboundId: 3, lane: 'spray', poolId: 4 }],
    });
    post.mockResolvedValue({
      success: true,
      obj: { nft: 'table inet lucx_spray {}', fallback: '', files: [], notes: ['note one'] },
    } as never);
    renderWithProviders(<RulesTab />);
    fireEvent.mouseDown(screen.getAllByRole('combobox')[0]);
    fireEvent.click(await screen.findByText('#3 - spray'));
    fireEvent.click(screen.getByText('Generate rules'));
    expect(await screen.findByText('note one')).toBeTruthy();
    expect(screen.getByText('table inet lucx_spray {}')).toBeTruthy();
    const [url, body] = post.mock.calls[0] as [string, { laneId: number; format: string }];
    expect(url).toBe('/panel/api/spray/rules');
    expect(body.laneId).toBe(9);
    expect(body.format).toBe('openwrt');
  });

  it('sends the subscription id and no hand-typed URL for a client', async () => {
    const post = mockApi({
      '/panel/api/inbound-lanes/list': [{ id: 9, inboundId: 3, lane: 'spray', poolId: 4 }],
    });
    post.mockResolvedValue({
      success: true,
      obj: { nft: 'table inet lucx_spray {}', fallback: '', files: [], notes: [] },
    } as never);
    renderWithProviders(<RulesTab subId="abc123" />);
    expect(
      screen.queryByText('Rules URL on the subscription server (optional, for cron)'),
    ).toBeNull();
    fireEvent.click(screen.getByText('Generate rules'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const [, body] = post.mock.calls[0] as [string, { subId: string; fetchUrl: string }];
    expect(body.subId).toBe('abc123');
    expect(body.fetchUrl).toBe('');
  });

  it('keeps S4 behind an override and sends 0 so the server reads it from the inbound', async () => {
    const post = mockApi({
      '/panel/api/inbound-lanes/list': [{ id: 9, inboundId: 3, lane: 'spray', poolId: 4 }],
    });
    post.mockResolvedValue({
      success: true,
      obj: { nft: 'x', fallback: '', files: [], notes: [] },
    } as never);
    renderWithProviders(<RulesTab subId="abc123" />);
    expect(screen.queryByLabelText('AWG S4 value')).toBeNull();
    fireEvent.click(screen.getByText('Generate rules'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const [, body] = post.mock.calls[0] as [string, { s4: number; wanDev: string }];
    expect(body.s4).toBe(0);
    expect(body.wanDev).toBe('');
  });

  it('shows the one-line installer first, with copy buttons, and the files as a fallback', async () => {
    const post = mockApi({
      '/panel/api/inbound-lanes/list': [{ id: 9, inboundId: 3, lane: 'spray', poolId: 4 }],
    });
    const cmd = "curl -fsSL 'https://p.example.com/sub/abc123/spray.sh?lane=9' | sh";
    post.mockResolvedValue({
      success: true,
      obj: {
        nft: 'table inet lucx_spray {}',
        fallback: '',
        files: [],
        notes: [],
        install: cmd,
        installWget: "wget -qO- 'https://p.example.com/sub/abc123/spray.sh?lane=9' | sh",
      },
    } as never);
    renderWithProviders(<RulesTab subId="abc123" />);
    fireEvent.click(screen.getByText('Generate rules'));
    const field = (await screen.findByDisplayValue(cmd)) as HTMLInputElement;
    expect(field.readOnly).toBe(true);
    expect(screen.getByDisplayValue(`${cmd} -s -- --uninstall`)).toBeTruthy();
    const files = screen.getByText('Files (manual installation)');
    expect(field.compareDocumentPosition(files) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    fireEvent.click(screen.getByRole('button', { name: /Copy: curl/ }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(cmd));
  });
});
