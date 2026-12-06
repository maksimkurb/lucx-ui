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
import { applyAwgVersion, buildAwgClientConfig, isAwgClient } from './wireguardConfig';

export interface KernelAwgConfig {
  ib: InboundOption;
  ceiling: AwgVersion;
  version: AwgVersion;
  text: string;
  loading: boolean;
  error: string;
}

// An inbound with a spray/mirror/canonical lane gets its .conf from the server (the same text the
// subscription serves: pool main address, listen port, lane line); the others are built in the browser.
export function useKernelAwgConfigs(
  client: ClientRecord | null | undefined,
  inbounds: InboundOption[],
  publicHost: string,
  versionById: Record<number, AwgVersion>,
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
    return inbounds.map((ib, i) => {
      const ceiling = awgVersionCeiling(ib.awgVersion);
      const version = versionById[ib.id] ?? ceiling;
      if (!ib.sprayMainAddress) {
        return {
          ib,
          ceiling,
          version,
          text: buildAwgClientConfig(client, ib, host, publicHost, version),
          loading: false,
          error: '',
        };
      }
      const q = queries[i];
      return {
        ib,
        ceiling,
        version,
        text: q?.data ? applyAwgVersion(q.data, version) : '',
        loading: !!q && q.isPending,
        error: q?.error ? String((q.error as Error).message || q.error) : '',
      };
    });
  }, [client, inbounds, publicHost, versionById, queries]);
}
