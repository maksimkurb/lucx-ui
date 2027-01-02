// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Alert, Button, Col, Empty, Row, Select, Space, Statistic, Table, Tag, theme } from 'antd';
import type { ColumnsType } from 'antd/es/table';

import { keys } from '@/api/queryKeys';
import { poolsApi } from '@/api/pools';
import type { LaneClientLive, LaneLive, LanePacket } from '@/generated/types';
import { endpoint, requestHistory, requestPath } from '@/lib/spray-live';

import { PoolsIntro } from './CrudTab';
import SprayMap from './SprayMap';
import { useLocalInboundOptions } from './tabs';

const RECENT = 8;
const HISTORY = 6;
const NO_PACKETS: LanePacket[] = [];

const busiest = (cs: LaneClientLive[]) =>
  cs.reduce<LaneClientLive | undefined>(
    (a, b) => (!a || b.requests + b.replies > a.requests + a.replies ? b : a),
    undefined,
  );

// LiveTab polls one lane every second; the server captures only while it is polled.
export default function LiveTab() {
  const { t, i18n } = useTranslation();
  const { token } = theme.useToken();
  const inbounds = useLocalInboundOptions();
  const [laneChoice, setLane] = useState<number>();
  const [clientChoice, setClient] = useState<string>();
  const [showRequests, setShowRequests] = useState(true);
  const [showReplies, setShowReplies] = useState(true);
  const [paused, setPaused] = useState(false);
  const { data: laneData, isPending } = useQuery({
    queryKey: keys.pools('lanes'),
    queryFn: () => poolsApi.lanes.list(),
  });
  const lanes = (laneData?.success ? (laneData.obj ?? []) : []).filter((l) => l.enable);
  const laneId = laneChoice ?? (lanes.find((l) => l.lane === 'spray') ?? lanes[0])?.id;

  const since = useRef(0);
  useEffect(() => {
    since.current = 0;
  }, [laneId]);
  const { data } = useQuery({
    queryKey: keys.pools(`live-${laneId}`),
    queryFn: async () => {
      const res = await poolsApi.laneLive(laneId ?? 0, since.current);
      if (res.success && res.obj) since.current = res.obj.seq;
      return res;
    },
    enabled: laneId !== undefined && !paused,
    refetchInterval: 1000,
    gcTime: 0,
  });
  const live: LaneLive | null = data?.success ? data.obj : null;
  const clients = live?.clients ?? [];
  const client =
    clients.find((c) => c.key === clientChoice) ??
    (clientChoice === undefined ? busiest(clients) : undefined);

  // The first answer with traffic settles the choice, so the map does not jump between clients.
  if (clientChoice === undefined && client && client.requests + client.replies > 0) {
    setClient(client.key);
  }

  const [view, setView] = useState({
    source: null as LaneLive | null,
    key: '' as string | undefined,
    packets: NO_PACKETS,
    recent: NO_PACKETS,
    history: [] as string[],
  });
  if (live && (view.source !== live || view.key !== client?.key)) {
    const packets = live.packets.filter((p) => p.client === client?.key);
    const same = view.key === client?.key;
    setView({
      source: live,
      key: client?.key,
      packets,
      recent: [...[...packets].reverse(), ...(same ? view.recent : [])].slice(0, 200),
      history: requestHistory(same ? view.history : [], packets, HISTORY),
    });
  }

  if (!isPending && lanes.length === 0) {
    return <Empty description={t('pages.pools.live.noLanes')} />;
  }

  const num = (v: number) =>
    v.toLocaleString(i18n.language, { maximumFractionDigits: v < 10 ? 1 : 0 });
  const rate = (v: number) => t('pages.pools.live.rate', { n: num(v) });
  const path = client ? requestPath(client) : 'idle';
  const lastRequest = view.recent.find((p) => !p.reply);
  const heldFor =
    live && client?.lastMoveAt
      ? Math.max(0, Math.round((live.now - client.lastMoveAt) / 1000))
      : live?.windowSec;
  const pathText = {
    idle: '—',
    packet: t('pages.pools.live.pathPacket'),
    held: t('pages.pools.live.pathHeld', {
      sec: client?.lastMoveAt ? heldFor : `> ${heldFor}`,
    }),
  }[path];
  const quiet = client && client.requests + client.replies === 0;
  const stats: [string, string][] = client
    ? [
        [t('pages.pools.live.requests'), rate(client.reqRate)],
        [t('pages.pools.live.replies'), rate(client.repRate)],
        [t('pages.pools.live.reqAddrs'), num(client.reqAddrs)],
        [t('pages.pools.live.repAddrs'), num(client.repAddrs)],
        [
          t('pages.pools.live.same'),
          client.replies ? `${num((100 * client.same) / client.replies)} %` : '—',
        ],
        [t('pages.pools.live.path'), pathText],
      ]
    : [];
  const dot = (color: string) => (
    <span
      style={{
        display: 'inline-block',
        width: 9,
        height: 9,
        borderRadius: '50%',
        background: color,
        marginInlineEnd: 6,
      }}
    />
  );
  const columns: ColumnsType<LanePacket> = [
    {
      title: t('pages.pools.live.dir'),
      dataIndex: 'reply',
      render: (reply: boolean) => (
        <>
          {dot(reply ? token.green : token.blue)}
          {reply ? t('pages.pools.live.replies') : t('pages.pools.live.requests')}
        </>
      ),
    },
    {
      title: t('pages.pools.live.from'),
      key: 'from',
      render: (_: unknown, p: LanePacket) =>
        p.reply ? endpoint(p.server, p.serverPort) : endpoint(p.peer, p.peerPort),
    },
    {
      title: t('pages.pools.live.to'),
      key: 'to',
      render: (_: unknown, p: LanePacket) =>
        p.reply ? endpoint(p.peer, p.peerPort) : endpoint(p.server, p.serverPort),
    },
    { title: t('pages.pools.live.bytes'), dataIndex: 'size', align: 'right' },
  ];
  const recent = view.recent.filter((p) => (p.reply ? showReplies : showRequests)).slice(0, RECENT);

  return (
    <>
      <PoolsIntro text={t('pages.pools.intro.live')} doc="lanes" />
      <Space wrap style={{ marginBottom: 16 }}>
        <Select
          aria-label={t('pages.pools.f.lane')}
          style={{ minWidth: 220 }}
          value={laneId}
          onChange={(id: number) => {
            setLane(id);
            setClient(undefined);
          }}
          options={lanes.map((l) => ({
            value: l.id,
            label: `${inbounds.find((o) => o.value === l.inboundId)?.label ?? `#${l.inboundId}`} · ${l.lane}`,
          }))}
        />
        <Select
          aria-label={t('pages.pools.live.client')}
          placeholder={t('pages.pools.live.client')}
          style={{ minWidth: 180 }}
          value={client?.key}
          onChange={setClient}
          options={clients.map((c) => ({
            value: c.key,
            label: c.key ? c.name || c.key : t('pages.pools.live.others'),
          }))}
        />
        <Button
          type={showRequests ? 'primary' : 'default'}
          aria-pressed={showRequests}
          onClick={() => setShowRequests(!showRequests)}
        >
          {t('pages.pools.live.requests')}
        </Button>
        <Button
          type={showReplies ? 'primary' : 'default'}
          aria-pressed={showReplies}
          onClick={() => setShowReplies(!showReplies)}
        >
          {t('pages.pools.live.replies')}
        </Button>
        <Button onClick={() => setPaused(!paused)}>
          {paused ? t('pages.pools.live.resume') : t('pages.pools.live.pause')}
        </Button>
      </Space>
      {data && !data.success && (
        <Alert type="error" showIcon title={data.msg} style={{ marginBottom: 12 }} />
      )}
      {quiet && (
        <Alert
          type="warning"
          showIcon
          title={t('pages.pools.live.idle')}
          style={{ marginBottom: 12 }}
        />
      )}
      {client?.key === '' && (
        <Alert
          type="info"
          showIcon
          title={t('pages.pools.live.othersHint')}
          style={{ marginBottom: 12 }}
        />
      )}
      <Row gutter={[16, 12]} style={{ marginBottom: 16 }}>
        {stats.map(([title, value]) => (
          <Col key={title} xs={12} md={8} xl={4}>
            <Statistic
              title={title}
              value={value}
              formatter={(v) => v}
              styles={{ content: { fontSize: 20 } }}
            />
          </Col>
        ))}
      </Row>
      <Space wrap size="middle" style={{ marginBottom: 8, color: token.colorTextSecondary }}>
        <span>
          {dot(token.blue)}
          {t('pages.pools.live.legendReq')}
        </span>
        <span>
          {dot(token.green)}
          {t('pages.pools.live.legendRep')}
        </span>
      </Space>
      <SprayMap
        key={`${laneId}/${client?.key}`}
        packets={view.packets}
        peers={client?.peerList ?? []}
        showRequests={showRequests}
        showReplies={showReplies}
        paused={paused}
        heldCell={path === 'held' ? lastRequest?.cell : undefined}
        label={t('pages.pools.live.map')}
        peersLabel={t('pages.pools.live.peers', { n: client?.peers ?? 0 })}
        poolLabel={t('pages.pools.live.pool', { prefix: (live?.prefixes ?? []).join(', ') })}
        cellInfo={(requests, replies, held) => [
          t('pages.pools.live.tipReq', { n: requests }),
          t('pages.pools.live.tipRep', { n: replies }),
          ...(held ? [t('pages.pools.live.legendNow')] : []),
        ]}
      />
      {path === 'held' && view.history.length > 0 && (
        <div style={{ marginTop: 16 }}>
          <div style={{ marginBottom: 6 }}>{t('pages.pools.live.history')}</div>
          <Space wrap size={4}>
            {view.history.map((a, i) => (
              <Tag
                key={`${i}-${a}`}
                color={i === view.history.length - 1 ? 'blue' : undefined}
                style={{ fontFamily: token.fontFamilyCode }}
              >
                {a}
              </Tag>
            ))}
          </Space>
        </div>
      )}
      <Table<LanePacket>
        style={{ marginTop: 16 }}
        size="small"
        title={() => t('pages.pools.live.recent')}
        rowKey="seq"
        columns={columns}
        dataSource={recent}
        pagination={false}
        scroll={{ x: 'max-content' }}
      />
      <p style={{ color: token.colorTextSecondary }}>
        {t('pages.pools.live.note', { n: live?.divisor ?? 1 })}
      </p>
    </>
  );
}
