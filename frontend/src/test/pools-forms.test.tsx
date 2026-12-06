// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import {
  LanesTab,
  PoolsTab,
  ProfilesTab,
  TunnelsTab,
  inboundLabel,
  parseTargetKey,
  profileFromForm,
  profileToForm,
  targetKey,
  usePoolsText,
} from '@/pages/pools/tabs';
import RulesTab from '@/pages/pools/RulesTab';

import { listSelectOptions, renderWithProviders } from './test-utils';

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

  it('sends the outgoing IPv6 option', async () => {
    const post = mockApi();
    renderWithProviders(<TunnelsTab />);
    await openAdd();
    const label = "Use for this server's outgoing IPv6";
    type('Name', 'he');
    type('Broker server IPv4', '203.0.113.10');
    fireEvent.click(screen.getByLabelText(label));
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    expect(sentBody(post, '/panel/api/ip6tunnels/add')).toMatchObject({ defaultEgress: true });
  });

  it('hides the outgoing IPv6 option for a natively routed tunnel', async () => {
    mockApi();
    renderWithProviders(<TunnelsTab />);
    await openAdd();
    const label = "Use for this server's outgoing IPv6";
    expect(screen.getByLabelText(label)).toBeTruthy();
    fireEvent.mouseDown(screen.getByLabelText('Tunnel type'));
    fireEvent.click(
      await screen.findByText('none', { selector: '.ant-select-item-option-content div' }),
    );
    await screen.findByLabelText('Prefixes routed to this server');
    expect(screen.queryByLabelText(label)).toBeNull();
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

const INBOUNDS = [
  { id: 1, remark: 'main', protocol: 'awg', port: 51820 },
  { id: 2, remark: '', protocol: 'vless', port: 443 },
  { id: 9, remark: 'far', protocol: 'awg', port: 1000, nodeId: 3 },
];
const TARGETS = [
  {
    nodeId: null,
    nodeName: '',
    inboundId: 1,
    port: 51820,
    remark: 'main',
    lane: 'mirror',
    poolId: 4,
    poolName: 'he',
  },
  {
    nodeId: 3,
    nodeName: 'fra',
    inboundId: 7,
    port: 2000,
    remark: '',
    lane: 'hop',
    poolId: 5,
    poolName: 'eu',
  },
];

function mockLists() {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: {} } as never);
  vi.spyOn(HttpUtil, 'get').mockImplementation((async (url: string) => {
    if (url.endsWith('/inbounds/options')) return { success: true, obj: INBOUNDS };
    if (url.endsWith('/inbound-lanes/targets')) return { success: true, obj: TARGETS };
    if (url.endsWith('/inbound-lanes/list'))
      return { success: true, obj: [{ id: 1, inboundId: 1, lane: 'hop', poolId: 4 }] };
    return { success: true, obj: [] };
  }) as never);
  return post;
}

describe('inbound select of a lane', () => {
  it('labels inbounds, hides node inbounds and renders the label in the table', async () => {
    mockLists();
    renderWithProviders(<LanesTab />);
    expect(await screen.findByText('#1 main (awg:51820)')).toBeTruthy();
    fireEvent.click(screen.getByText('Add'));
    await waitFor(() => expect(document.getElementById('inboundId')).not.toBeNull());
    expect(listSelectOptions('inboundId')).toEqual(['#1 main (awg:51820)', '#2 (vless:443)']);
  });

  it('formats the label', () => {
    expect(inboundLabel({ id: 5, remark: 'x', protocol: 'awg', port: 1 })).toBe('#5 x (awg:1)');
    expect(inboundLabel({ id: 5 })).toBe('#5');
  });
});

describe('lane target of a profile', () => {
  const base = {
    id: 1,
    name: 'p',
    lane: 'hop',
    pick: 'session',
    intervalSec: '',
    n: 3,
    addrs: 0,
    ports: 0,
    clientPorts: 0,
    createdAt: 0,
    updatedAt: 0,
  };

  it('round-trips a node target through the select value', () => {
    const row = { ...base, lane: 'mirror', nodeId: 3, inboundId: 7, poolId: 5 };
    const form = profileToForm(row);
    expect(form.target).toBe('3:7:mirror');
    expect(parseTargetKey(form.target)).toEqual({
      nodeId: 3,
      inboundId: 7,
      lane: 'mirror',
    });
    // The node's pool id means nothing here, so it is never stored.
    expect(profileFromForm({ ...form, lane: 'hop' })).toMatchObject({
      lane: 'mirror',
      nodeId: 3,
      inboundId: 7,
      poolId: 0,
    });
  });

  it('keeps a local target local and an empty selection untargeted', () => {
    expect(targetKey(null, 1, 'mirror')).toBe('0:1:mirror');
    expect(profileFromForm({ name: 'a', target: '0:1:mirror' })).toMatchObject({
      lane: 'mirror',
      nodeId: null,
      inboundId: 1,
      poolId: 0,
    });
    const none = profileFromForm({ name: 'a', lane: 'canonical', target: undefined });
    expect(none).toMatchObject({ lane: 'canonical', nodeId: null, inboundId: 0, poolId: 0 });
    expect(profileToForm({ ...base, inboundId: 0, poolId: 0 }).target).toBeUndefined();
  });

  it('offers the targets, hides Lane once one is chosen and saves its fields', async () => {
    const post = mockLists();
    renderWithProviders(<ProfilesTab />);
    fireEvent.click(await screen.findByText('Add'));
    await screen.findByLabelText('Name');
    // Escape (used by listSelectOptions) would close the modal, so open the list by hand.
    const sel = document.getElementById('target')!.closest('.ant-select')!;
    await waitFor(() => {
      fireEvent.mouseDown(sel);
      expect(document.querySelectorAll('.ant-select-item-option')).toHaveLength(2);
    });
    expect(screen.getByLabelText('Lane')).toBeTruthy();
    fireEvent.click(await screen.findByText('fra: #7 (2000) - hop - eu'));
    await waitFor(() => expect(screen.queryByLabelText('Lane')).toBeNull());
    type('Name', 'awg-prof');
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(post).toHaveBeenCalled());
    expect(sentBody(post, '/panel/api/spray-profiles/add')).toMatchObject({
      name: 'awg-prof',
      lane: 'hop',
      nodeId: 3,
      inboundId: 7,
      poolId: 0,
    });
  });
});
