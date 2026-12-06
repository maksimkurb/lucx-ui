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
import { OPEN_SUB_MANAGER_EVENT } from '@/pages/xray/outbounds/outbounds-tab-helpers';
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
    tag: 'p-home',
    remark: 'Home',
    enable: true,
    settings: SETTINGS,
    sprayProfileId: 0,
    sprayLaneUrl: 'https://d.example.com/sub/abc/spray.json',
    sprayPick: '',
    sprayIntervalSec: 0,
    sprayIntervalMaxSec: 0,
    subscriptionId: 2,
    created_at: 0,
    updated_at: 0,
    ...over,
  };
}

describe('AWG outbound managed by an outbound subscription', () => {
  it('shows the source and makes the tunnel read-only, except the lane pick', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
    renderWithProviders(
      <AwgOutboundFormModal
        open
        initial={{ ...row(), subscriptionRemark: 'My provider' } as never}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    );
    expect(await screen.findByText(/Managed by the outbound subscription/)).toBeTruthy();
    expect((screen.getByPlaceholderText('awgo-1') as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByPlaceholderText('up.example.com:51820') as HTMLInputElement).disabled).toBe(
      true,
    );
    expect(
      (screen.getByLabelText('Lane URL from the subscription') as HTMLInputElement).disabled,
    ).toBe(true);
    expect(screen.getByRole('button', { name: 'Paste .conf' }).hasAttribute('disabled')).toBe(true);
    expect(screen.getByLabelText('Path pick')).toBeTruthy();
    expect(screen.getByLabelText('Path pick').closest('.ant-select')?.className).not.toContain(
      'ant-select-disabled',
    );
  });

  it('leaves a hand-made outbound editable', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
    renderWithProviders(
      <AwgOutboundFormModal
        open
        initial={row({ subscriptionId: 0 })}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    );
    await screen.findByLabelText('Path pick');
    expect(screen.queryByText(/Managed by the outbound subscription/)).toBeNull();
    expect((screen.getByPlaceholderText('awgo-1') as HTMLInputElement).disabled).toBe(false);
  });

  it('asks the page to open the subscription manager', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
    const opened = vi.fn();
    window.addEventListener(OPEN_SUB_MANAGER_EVENT, opened);
    renderWithProviders(
      <AwgOutboundFormModal open initial={row()} onClose={() => {}} onSaved={() => {}} />,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Open outbound subscriptions' }));
    expect(opened).toHaveBeenCalled();
    window.removeEventListener(OPEN_SUB_MANAGER_EVENT, opened);
  });

  it('names the subscription in the list and refuses a delete by hand', async () => {
    vi.spyOn(HttpUtil, 'get').mockImplementation((async (url: string) => {
      if (String(url).endsWith('/awg-outbounds/list')) {
        return {
          success: true,
          obj: [{ ...row(), status: 'disabled', subscriptionRemark: 'My provider' }],
        };
      }
      return { success: true, obj: [] };
    }) as never);
    renderWithProviders(<AwgOutboundsTab />);
    expect(await screen.findByText(/Subscription: /)).toBeTruthy();
    const del = screen.getByRole('button', { name: 'Delete' });
    await waitFor(() => expect(del.hasAttribute('disabled')).toBe(true));
  });
});
