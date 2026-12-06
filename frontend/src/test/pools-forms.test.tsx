// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import { LanesTab, PoolsTab, ProfilesTab, TunnelsTab, usePoolsText } from '@/pages/pools/tabs';
import RulesTab from '@/pages/pools/RulesTab';

import { renderWithProviders } from './test-utils';

afterEach(() => vi.restoreAllMocks());

function mockApi() {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: {} } as never);
  vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
  return post;
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

async function openAdd() {
  fireEvent.click(await screen.findByText('Add'));
  await screen.findByLabelText('Name');
}

function sentBody(post: ReturnType<typeof mockApi>, url: string) {
  const call = post.mock.calls.find((c) => c[0] === url);
  if (!call) throw new Error(`no POST to ${url}`);
  return call[1] as Record<string, unknown>;
}

describe('pool form', () => {
  it('saves typed values, a preset block size and an arbitrary one', async () => {
    const post = mockApi();
    renderWithProviders(<PoolsTab />);
    await openAdd();
    type('Name', 'main-pool');
    type('Prefixes', '2001:db8:1::/48');
    type('Main server address, IPv6', '2001:db8:1::5');
    fireEvent.click(screen.getByText('/56'));
    type('Blocked block size, IPv4', '29');
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const body = sentBody(post, '/panel/api/address-pools/add');
    expect(body).toMatchObject({
      name: 'main-pool',
      items: [{ source: 'static', prefix: '2001:db8:1::/48' }],
      canonical6: '2001:db8:1::5',
      ban6: 56,
      ban4: 29,
    });
  });

  it('names the missing prefix with an example instead of a generic message', async () => {
    mockApi();
    renderWithProviders(<PoolsTab />);
    await openAdd();
    type('Name', 'x');
    fireEvent.click(screen.getByText('Save'));
    expect(
      await screen.findByText('Add at least one prefix, for example 2001:db8:1::/48, or tunnel:1'),
    ).toBeTruthy();
  });
});

describe('tunnel form', () => {
  it('shows only the sit fields and saves them', async () => {
    const post = mockApi();
    renderWithProviders(<TunnelsTab />);
    await openAdd();
    expect(screen.queryByLabelText('Preshared key (optional)')).toBeNull();
    expect(screen.queryByLabelText('Broker server IPv6')).toBeNull();
    type('Name', 'he');
    type('Broker server IPv4', '203.0.113.10');
    type("This server's IPv6 inside the tunnel (with prefix length)", '2001:db8:1::2/64');
    type("Broker's IPv6 inside the tunnel (gateway)", '2001:db8:1::1/64');
    type('Routed prefixes', '2001:db8:abcd::/48');
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    expect(sentBody(post, '/panel/api/ip6tunnels/add')).toMatchObject({
      name: 'he',
      type: 'sit',
      remote: '203.0.113.10',
      local: 'auto',
      innerLocal: '2001:db8:1::2/64',
      innerRemote: '2001:db8:1::1/64',
      prefixes: ['2001:db8:abcd::/48'],
      mtu: 1480,
      wgKeepalive: 0,
    });
  });

  it('switches to the WireGuard fields and sends the preshared key, keepalive and port', async () => {
    const post = mockApi();
    renderWithProviders(<TunnelsTab />);
    await openAdd();
    fireEvent.mouseDown(screen.getByLabelText('Tunnel type'));
    fireEvent.click(
      await screen.findByText('wireguard', { selector: '.ant-select-item-option-content div' }),
    );
    expect(await screen.findByLabelText('Preshared key (optional)')).toBeTruthy();
    expect(screen.queryByLabelText('Broker server IPv4')).toBeNull();
    expect(screen.queryByLabelText('IPv4 update URL')).toBeNull();
    expect(screen.queryByLabelText('TTL')).toBeNull();
    type('Name', 'wg');
    type('Broker endpoint (host:port)', 'vpn.example.com:51820');
    type("This server's private key", 'PRIV');
    type('Broker public key', 'PEER');
    type('Preshared key (optional)', 'PSK');
    type('Listen port', '51820');
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const body = sentBody(post, '/panel/api/ip6tunnels/add');
    expect(body).toMatchObject({
      type: 'wireguard',
      remote: 'vpn.example.com:51820',
      wgPrivateKey: 'PRIV',
      wgPeerPublicKey: 'PEER',
      wgPresharedKey: 'PSK',
      wgKeepalive: 25,
      wgListenPort: 51820,
      updateUrl: '',
    });
  });

  it('offers only the prefixes for a natively routed tunnel', async () => {
    mockApi();
    renderWithProviders(<TunnelsTab />);
    await openAdd();
    fireEvent.mouseDown(screen.getByLabelText('Tunnel type'));
    fireEvent.click(
      await screen.findByText('none', { selector: '.ant-select-item-option-content div' }),
    );
    expect(await screen.findByLabelText('Prefixes routed to this server')).toBeTruthy();
    for (const gone of ['Broker server IPv4', 'MTU', 'TTL', 'Preshared key (optional)'])
      expect(screen.queryByLabelText(gone)).toBeNull();
  });
});

describe('every field has an explanation', () => {
  it('renders a help icon next to each label of the lane form', async () => {
    mockApi();
    renderWithProviders(<LanesTab />);
    fireEvent.click(await screen.findByText('Add'));
    const items = await waitFor(() => {
      const found = document.querySelectorAll('.ant-modal .ant-form-item');
      if (found.length === 0) throw new Error('modal not open');
      return Array.from(found);
    });
    for (const item of items) {
      expect(item.querySelector('.anticon-question-circle'), item.textContent ?? '').not.toBeNull();
    }
  });

  it('covers the profile form and the router rules form too', async () => {
    mockApi();
    const { unmount } = renderWithProviders(<ProfilesTab />);
    fireEvent.click(await screen.findByText('Add'));
    await screen.findByLabelText('Name');
    for (const item of document.querySelectorAll('.ant-modal .ant-form-item'))
      expect(item.querySelector('.anticon-question-circle'), item.textContent ?? '').not.toBeNull();
    unmount();
    renderWithProviders(<RulesTab />);
    const rules = Array.from(document.querySelectorAll('form .ant-form-item')).filter(
      (el) => el.querySelector('label') !== null,
    );
    expect(rules.length).toBeGreaterThanOrEqual(8);
    for (const item of rules)
      expect(item.querySelector('.anticon-question-circle'), item.textContent ?? '').not.toBeNull();
  });
});

describe('update URL tip', () => {
  it('keeps the {ip} and {secret} placeholders literal instead of interpolating them away', () => {
    let text = '';
    function Probe() {
      text = usePoolsText()('tip.updateUrl');
      return null;
    }
    renderWithProviders(<Probe />);
    expect(text).toContain('?ip={ip}&key={secret}');
  });
});
