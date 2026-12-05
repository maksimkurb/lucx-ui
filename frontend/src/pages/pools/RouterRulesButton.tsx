// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { lazy, Suspense, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Button, Modal, Tooltip } from 'antd';
import { ApiOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { poolsApi } from '@/api/pools';

const RulesTab = lazy(() => import('./RulesTab'));

// True when some enabled lane serves routers, so the button is only shown where it can work.
export function useRouterLanes(): boolean {
  const { data } = useQuery({
    queryKey: keys.pools('lanes'),
    queryFn: () => poolsApi.lanes.list(),
    staleTime: 60000,
  });
  return (data?.success ? (data.obj ?? []) : []).some((l) => l.enable && l.lane !== 'hop');
}

interface Props {
  subId: string;
  name: string;
  // Icon only, for dense rows.
  compact?: boolean;
}

// RouterRulesButton opens the rules generator for the subscription of a client.
export default function RouterRulesButton({ subId, name, compact }: Props) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const available = useRouterLanes();
  if (!subId || !available) return null;
  const label = t('pages.pools.routerRules');
  return (
    <>
      <Tooltip title={label}>
        <Button
          size="small"
          type={compact ? 'text' : 'default'}
          icon={<ApiOutlined aria-hidden />}
          aria-label={label}
          onClick={() => setOpen(true)}
        >
          {compact ? null : label}
        </Button>
      </Tooltip>
      <Modal
        open={open}
        width={720}
        footer={null}
        destroyOnHidden
        title={t('pages.pools.routerRulesFor', { name })}
        onCancel={() => setOpen(false)}
      >
        <Suspense fallback={null}>
          <RulesTab subId={subId} />
        </Suspense>
      </Modal>
    </>
  );
}
