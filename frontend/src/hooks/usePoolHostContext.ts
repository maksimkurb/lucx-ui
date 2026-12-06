// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useQuery } from '@tanstack/react-query';
import { useEffect } from 'react';

import { keys } from '@/api/queryKeys';
import { poolsApi } from '@/api/pools';
import { type PoolHostContext, setActivePoolHostContext } from '@/lib/hosts/host-link';

// Loads the pool plans of hosts with a spray profile and registers them for the link builders.
export function usePoolHostContext(): void {
  const { data } = useQuery({
    queryKey: keys.pools('host-plans'),
    queryFn: async () => {
      const msg = await poolsApi.hostPlans();
      return msg.success && Array.isArray(msg.obj) ? msg.obj : [];
    },
  });
  useEffect(() => {
    if (!data || data.length === 0) {
      setActivePoolHostContext(undefined);
      return;
    }
    const ctx: PoolHostContext = {
      plan: (record, inboundId) => {
        const row = data.find(
          (r) => r.profileId === record.sprayProfileId && r.inboundId === inboundId,
        );
        if (!row) return undefined;
        return {
          spec: {
            prefixes: row.prefixes,
            ban6: row.ban6,
            ban4: row.ban4,
            canonical6: row.canonical6 || undefined,
            canonical4: row.canonical4 || undefined,
          },
          portStart: row.portStart,
          portEnd: row.portEnd,
          n: row.n > 0 ? row.n : 3,
        };
      },
    };
    setActivePoolHostContext(ctx);
    return () => setActivePoolHostContext(undefined);
  }, [data]);
}
