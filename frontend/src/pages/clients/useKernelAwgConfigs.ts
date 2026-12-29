// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useMemo } from 'react';
import { useQueries } from '@tanstack/react-query';

import type { ClientRecord, InboundOption } from '@/hooks/useClients';
import { awgVersionCeiling } from '@/lib/xray/inbound-link';
import type { AwgVersion } from '@/lib/xray/inbound-link';
import { HttpUtil } from '@/utils';
import type { HostRecord } from '@/schemas/api/host';
import { tunnelConfigEndpoints, tunnelEndpointLabel } from './tunnelEndpoints';
import { applyAwgVersion, buildAwgClientConfig, isAwgClient } from './wireguardConfig';

export interface KernelAwgConfig {
  ib: InboundOption;
  ceiling: AwgVersion;
  version: AwgVersion;
  endpoint: string;
  text: string;
  loading: boolean;
  error: string;
}

const NO_HOSTS: HostRecord[] = [];

// The server joins one conf per advertised Host with this separator (SubAwgService.getAwg).
const CONF_SEPARATOR = '\n\n# ---\n\n';

function confEndpoint(conf: string): string {
  return /^Endpoint = (.+)$/m.exec(conf)?.[1]?.trim() ?? '';
}

// An inbound with a spray/mirror/canonical lane gets its .conf from the server (the same text the
// subscription serves: pool main address, listen port, lane line); the others are built in the browser.
export function useKernelAwgConfigs(
  client: ClientRecord | null | undefined,
  inbounds: InboundOption[],
  publicHost: string,
  versionById: Record<number, AwgVersion>,
  hosts: HostRecord[] = NO_HOSTS,
): KernelAwgConfig[] {
  const enabled = !!client && !!client.email && isAwgClient(client);
  const queries = useQueries({
    queries: inbounds.map((ib) => ({
      queryKey: ['clients', 'awgConf', client?.email ?? '', ib.id],
      enabled: enabled && !!ib.sprayMainAddress,
      staleTime: 0,
      queryFn: async (): Promise<string> => {
        const msg = await HttpUtil.get<{ body?: string }>(
          '/panel/api/clients/awgConf',
          { email: client?.email ?? '', inboundId: ib.id },
          { silent: true },
        );
        const body = msg.success && typeof msg.obj?.body === 'string' ? msg.obj.body.trim() : '';
        if (!body) throw new Error(msg.msg || 'empty AWG config');
        return body;
      },
    })),
  });
  return useMemo(() => {
    if (!client || !isAwgClient(client)) return [];
    const host = window.location.hostname;
    return inbounds.flatMap((ib, i): KernelAwgConfig[] => {
      const ceiling = awgVersionCeiling(ib.awgVersion);
      const version = versionById[ib.id] ?? ceiling;
      const endpoints = tunnelConfigEndpoints(ib, hosts, host, publicHost);
      if (endpoints.length === 0) return [];
      if (!ib.sprayMainAddress) {
        return endpoints.map((ep) => ({
          ib,
          ceiling,
          version,
          endpoint: tunnelEndpointLabel(ep),
          text: buildAwgClientConfig(client, ib, host, publicHost, version, ep),
          loading: false,
          error: '',
        }));
      }
      const q = queries[i];
      const confs = q?.data ? q.data.split(CONF_SEPARATOR) : [''];
      return confs.map((conf) => ({
        ib,
        ceiling,
        version,
        endpoint: confEndpoint(conf),
        text: conf ? applyAwgVersion(conf, version) : '',
        loading: !!q && q.isPending,
        error: q?.error ? String((q.error as Error).message || q.error) : '',
      }));
    });
  }, [client, inbounds, publicHost, versionById, hosts, queries]);
}
