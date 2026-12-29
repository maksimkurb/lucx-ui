import { describe, expect, it, vi, afterEach } from 'vitest';
import { renderHook, waitFor } from '@testing-library/react';
import { QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';

import { HttpUtil } from '@/utils';
import type { ClientRecord, InboundOption } from '@/hooks/useClients';
import { applyAwgVersion, buildAwgClientConfig } from '@/pages/clients/wireguardConfig';
import { useKernelAwgConfigs } from '@/pages/clients/useKernelAwgConfigs';

import { makeTestQueryClient } from './test-utils';

afterEach(() => vi.restoreAllMocks());

const client = {
  id: 1,
  email: 'a@example.com',
  privateKey: 'cPriv=',
  allowedIPs: '10.0.0.2/32',
  inboundIds: [7],
} as unknown as ClientRecord;

const laneInbound = {
  id: 7,
  tag: 'awg',
  remark: 'AWG',
  protocol: 'awg',
  port: 51820,
  enable: true,
  awgVersion: '3',
  wgPublicKey: 'sPub=',
  sprayMainAddress: '2001:db8::10',
} as unknown as InboundOption;

const SERVER_CONF =
  '[Interface]\nPrivateKey = cPriv=\nListenPort = 51821\nS3 = 20\nI1 = <b 0xaa>\n\n[Peer]\nPublicKey = sPub=\nEndpoint = [2001:db8::10]:51820\nPersistentKeepalive = 15-25';

describe('lane inbound endpoint in the browser builders', () => {
  it('uses the pool main address, bracketed, instead of the panel host', () => {
    const cfg = buildAwgClientConfig(client, laneInbound, 'panel.example.com', '');
    expect(cfg).toContain('Endpoint = [2001:db8::10]:51820');
    expect(cfg).not.toContain('panel.example.com');
  });

  it('keeps the panel host for an inbound without a lane', () => {
    const plain = { ...laneInbound, sprayMainAddress: undefined } as InboundOption;
    expect(buildAwgClientConfig(client, plain, 'panel.example.com', '')).toContain(
      'Endpoint = panel.example.com:51820',
    );
  });
});

describe('applyAwgVersion', () => {
  it('trims a server conf down to the chosen export version', () => {
    const v15 = applyAwgVersion(SERVER_CONF, '1.5');
    expect(v15).not.toContain('S3 =');
    expect(v15).not.toContain('I1 =');
    expect(v15).toContain('ListenPort = 51821');
    expect(v15).toContain('PersistentKeepalive = 15');
    expect(v15).not.toContain('15-25');
    expect(applyAwgVersion(SERVER_CONF, '3')).toContain('PersistentKeepalive = 15-25');
  });
});

describe('useKernelAwgConfigs', () => {
  function wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={makeTestQueryClient()}>{children}</QueryClientProvider>;
  }

  it('takes the conf of a lane inbound from the server and keeps the version selector', async () => {
    const get = vi
      .spyOn(HttpUtil, 'get')
      .mockResolvedValue({ success: true, obj: { body: SERVER_CONF } } as never);
    const { result } = renderHook(
      () => useKernelAwgConfigs(client, [laneInbound], '', { 7: '1.5' }),
      { wrapper },
    );
    expect(result.current[0].loading).toBe(true);
    await waitFor(() => expect(result.current[0].loading).toBe(false));
    expect(get).toHaveBeenCalledWith(
      '/panel/api/clients/awgConf',
      { email: 'a@example.com', inboundId: 7 },
      expect.anything(),
    );
    expect(result.current[0].text).toContain('ListenPort = 51821');
    expect(result.current[0].text).not.toContain('S3 =');
  });

  it('splits a server body with one conf per Host into separate configs', async () => {
    const second = SERVER_CONF.replace('[2001:db8::10]:51820', 'edge.example.com:443');
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({
      success: true,
      obj: { body: `${SERVER_CONF}\n\n# ---\n\n${second}` },
    } as never);
    const { result } = renderHook(() => useKernelAwgConfigs(client, [laneInbound], '', {}), {
      wrapper,
    });
    await waitFor(() => expect(result.current).toHaveLength(2));
    expect(result.current.map((c) => c.endpoint)).toEqual([
      '[2001:db8::10]:51820',
      'edge.example.com:443',
    ]);
    expect(result.current[0].text).not.toContain('edge.example.com');
  });

  it('reports a server error instead of a config that would not apply the lane', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: false, msg: 'boom' } as never);
    const { result } = renderHook(() => useKernelAwgConfigs(client, [laneInbound], '', {}), {
      wrapper,
    });
    await waitFor(() => expect(result.current[0].loading).toBe(false));
    expect(result.current[0].error).toContain('boom');
    expect(result.current[0].text).toBe('');
  });

  it('builds an inbound without a lane in the browser, no request', () => {
    const get = vi.spyOn(HttpUtil, 'get');
    const plain = { ...laneInbound, sprayMainAddress: undefined } as InboundOption;
    const { result } = renderHook(() => useKernelAwgConfigs(client, [plain], '', {}), { wrapper });
    expect(get).not.toHaveBeenCalled();
    expect(result.current[0].text).toContain('Endpoint =');
    expect(result.current[0].loading).toBe(false);
  });
});
