// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Popconfirm, Space, Table, Tooltip, Typography, message } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { PlusOutlined, ThunderboltOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { awgOutboundsApi } from '@/api/awg-outbounds';
import { poolsApi } from '@/api/pools';
import { fetchOutboundsTraffic } from '@/hooks/useXraySetting';
import type { AwgOutbound, AwgOutboundRow } from '@/schemas/awg-outbound';
import { SizeFormatter } from '@/utils';
import { AwgOutboundStatusBadge, parseAwgOutboundStatus } from './AwgOutboundStatusBadge';
import { AwgOutboundFormModal } from './AwgOutboundFormModal';

// LaneStatus shows the state of a lane taken from a subscription: what was applied, or why not.
function LaneStatus({ row }: { row: AwgOutboundRow }) {
  const { t } = useTranslation();
  if (!row.sprayLaneUrl || !row.sprayLane) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  const st = row.sprayLane;
  const when = st.fetchedAt ? new Date(st.fetchedAt * 1000).toLocaleString() : '';
  return (
    <Space direction="vertical" size={0}>
      {st.lane && (
        <Typography.Text>
          {t(`pages.pools.lane.${st.lane}`, st.lane)}
          {st.epoch ? ` · ${t('pages.pools.col.epochNow')} ${st.epoch}` : ''}
          {st.listenPort ? ` · ${st.listenPort}` : ''}
        </Typography.Text>
      )}
      {st.clientPoolPrefixes && st.clientPoolPrefixes.length > 0 && (
        <Typography.Text>
          {t('pages.xray.awgOutbound.laneClientPool', {
            n: st.clientPoolPrefixes.length,
            origin: st.clientPoolOrigin ?? '',
          })}
        </Typography.Text>
      )}
      {st.poolError && <Typography.Text type="warning">{st.poolError}</Typography.Text>}
      {st.endpointReplacedBy && (
        <Typography.Text type="warning">
          {t('pages.xray.awgOutbound.laneEndpointReplaced', { addr: st.endpointReplacedBy })}
        </Typography.Text>
      )}
      {when && (
        <Typography.Text type="secondary">
          {t('pages.xray.awgOutbound.laneFetched', { time: when })}
        </Typography.Text>
      )}
      {st.error && <Typography.Text type="danger">{st.error}</Typography.Text>}
      {!st.error && !st.fetchedAt && (
        <Typography.Text type="secondary">
          {t('pages.xray.awgOutbound.laneWaiting')}
        </Typography.Text>
      )}
    </Space>
  );
}

export function AwgOutboundsTab() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [rows, setRows] = useState<AwgOutboundRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<AwgOutbound | null>(null);
  const [messageApi, messageContextHolder] = message.useMessage();
  // Last outbound-test result per row: the toast is transient, the operator
  // asked for a persistent latency reading (Telegram, Slava 24.11).
  const [lastTest, setLastTest] = useState<Record<number, { ms: number }>>({});

  const trafficQuery = useQuery({
    queryKey: keys.xray.outboundsTraffic(),
    queryFn: fetchOutboundsTraffic,
    staleTime: Infinity,
    refetchInterval: 5000,
  });
  const trafficByTag = useMemo(() => {
    const m = new Map<string, { up: number; down: number }>();
    for (const r of trafficQuery.data ?? []) m.set(r.tag, r);
    return m;
  }, [trafficQuery.data]);

  async function reload() {
    setLoading(true);
    try {
      const res = await awgOutboundsApi.list();
      if (res.success) setRows(res.obj ?? []);
    } finally {
      setLoading(false);
    }
  }

  function afterMutate() {
    void reload();
    void queryClient.invalidateQueries({ queryKey: keys.xray.config() });
  }

  useEffect(() => {
    void reload();
  }, []);

  async function handleTest(row: AwgOutbound) {
    try {
      const res = await awgOutboundsApi.test(row.id);
      if (res.success && res.obj?.ok) {
        setLastTest((m) => ({ ...m, [row.id]: { ms: res.obj?.latency_ms ?? 0 } }));
        messageApi.success(`${t('pages.xray.awgOutbound.testOk')} (${res.obj?.latency_ms} ms)`);
      } else {
        messageApi.error(res.obj?.raw || res.msg || t('pages.xray.awgOutbound.test'));
      }
    } catch (e) {
      messageApi.error((e as Error)?.message || 'test failed');
    }
  }

  async function handleSprayTest(row: AwgOutbound) {
    try {
      const res = await poolsApi.sprayTest(row.id);
      if (!res.success || !res.obj) {
        messageApi.error(res.msg || t('pages.xray.awgOutbound.sprayTest'));
        return;
      }
      const o = res.obj;
      const pool = o.clientPool
        ? t('pages.pools.clientPool.fixed')
        : t('pages.pools.clientPool.off');
      const text = t('pages.xray.awgOutbound.sprayTestOk', {
        ok: o.succeeded,
        n: o.requests,
        pool,
        req: o.sets?.seen_req ?? 0,
        rep: o.sets?.seen_rep ?? 0,
      });
      if (o.ok) messageApi.success(text);
      else messageApi.error(o.error || text);
    } catch (e) {
      messageApi.error((e as Error)?.message || t('pages.xray.awgOutbound.sprayTest'));
    }
  }

  async function handleEnable(row: AwgOutbound, enable: boolean) {
    try {
      await awgOutboundsApi.enable(row.id, enable);
      afterMutate();
    } catch (e) {
      messageApi.error((e as Error)?.message || 'failed');
    }
  }

  async function handleDel(row: AwgOutbound) {
    try {
      await awgOutboundsApi.del(row.id);
      afterMutate();
    } catch (e) {
      messageApi.error((e as Error)?.message || 'failed');
    }
  }

  const columns: ColumnsType<AwgOutboundRow> = [
    { title: t('pages.xray.awgOutbound.tag'), dataIndex: 'tag', key: 'tag' },
    {
      title: t('pages.xray.awgOutbound.remark'),
      dataIndex: 'remark',
      key: 'remark',
      render: (remark: string, row: AwgOutboundRow) => (
        <Space direction="vertical" size={0}>
          {remark && <Typography.Text>{remark}</Typography.Text>}
          {row.subscriptionId > 0 && (
            <Typography.Text type="secondary">
              {t('pages.xray.awgOutbound.managedBy', {
                name: row.subscriptionRemark || `#${row.subscriptionId}`,
              })}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: t('pages.xray.awgOutbound.enable'),
      dataIndex: 'enable',
      key: 'enable',
      render: (enable: boolean) => (enable ? t('enable') : t('disable')),
    },
    {
      title: t('pages.xray.awgOutbound.status'),
      dataIndex: 'status',
      key: 'status',
      render: (s: string, row: AwgOutboundRow) => (
        <Space size={4}>
          <AwgOutboundStatusBadge status={parseAwgOutboundStatus(s)} />
          {lastTest[row.id] != null && (
            <Typography.Text type="secondary">{lastTest[row.id].ms} ms</Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: t('pages.xray.awgOutbound.laneStatus'),
      key: 'lane',
      render: (_: unknown, row: AwgOutboundRow) => <LaneStatus row={row} />,
    },
    {
      title: t('pages.inbounds.traffic'),
      key: 'traffic',
      // Durable counters come from the Xray stats pipe through the freedom
      // outbound this row dials with (sockopt.interface=awgo-N); the kernel
      // counters reset on every conf restart.
      render: (_: unknown, row: AwgOutboundRow) => {
        const tr = trafficByTag.get(row.tag);
        if (!tr) return <Typography.Text type="secondary">—</Typography.Text>;
        return (
          <Typography.Text>
            ↑{SizeFormatter.sizeFormat(tr.up)} ↓{SizeFormatter.sizeFormat(tr.down)}
          </Typography.Text>
        );
      },
    },
    {
      title: t('pages.xray.awgOutbound.actions'),
      key: 'actions',
      render: (_: unknown, row: AwgOutboundRow) => (
        <Space>
          <Button size="small" icon={<ThunderboltOutlined />} onClick={() => handleTest(row)}>
            {t('pages.xray.awgOutbound.test')}
          </Button>
          <Button size="small" onClick={() => handleSprayTest(row)}>
            {t('pages.pools.installDiag')}
          </Button>
          <Button
            size="small"
            onClick={() => {
              setEditing(row);
              setModalOpen(true);
            }}
          >
            {t('edit')}
          </Button>
          <Button size="small" onClick={() => handleEnable(row, !row.enable)}>
            {row.enable ? t('disable') : t('enable')}
          </Button>
          {row.subscriptionId > 0 ? (
            <Tooltip title={t('pages.xray.awgOutbound.managedDeleteTip')}>
              <Button size="small" danger disabled>
                {t('delete')}
              </Button>
            </Tooltip>
          ) : (
            <Popconfirm
              title={t('pages.xray.awgOutbound.deleteConfirm')}
              okText={t('delete')}
              cancelText={t('cancel')}
              onConfirm={() => handleDel(row)}
            >
              <Button size="small" danger>
                {t('delete')}
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ];

  return (
    <>
      {messageContextHolder}
      <Typography.Title level={5}>{t('pages.xray.awgOutbound.sectionTitle')}</Typography.Title>
      <div style={{ marginBottom: 16 }}>
        <Button
          type="primary"
          icon={<PlusOutlined aria-hidden />}
          onClick={() => {
            setEditing(null);
            setModalOpen(true);
          }}
        >
          {t('pages.xray.awgOutbound.add')}
        </Button>
      </div>
      <Table columns={columns} dataSource={rows} rowKey="id" loading={loading} />
      <AwgOutboundFormModal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        onSaved={afterMutate}
        initial={editing}
      />
    </>
  );
}
