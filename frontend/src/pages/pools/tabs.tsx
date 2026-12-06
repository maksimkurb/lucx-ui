// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Button, Tag, Tooltip, message } from 'antd';

import { keys } from '@/api/queryKeys';
import { SizeFormatter } from '@/utils';
import { poolsApi } from '@/api/pools';
import type { AddressPool, InboundLane, Ipv6Tunnel, SprayProfile } from '@/generated/types';

import CrudTab, { type FieldDef, type Values } from './CrudTab';

const toLines = (text: unknown): string[] =>
  String(text ?? '')
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
const fromLines = (list: string[] | undefined): string => (list ?? []).join('\n');
const num = (v: unknown): number => Number(v ?? 0) || 0;

const LANES = ['hop', 'mirror', 'canonical', 'spray'] as const;
const PICKS = ['packet', 'interval', 'session', 'mirror'] as const;

export function useLaneOptions() {
  const { t } = useTranslation();
  return LANES.map((l) => ({ value: l, label: t(`pages.pools.lane.${l}`) }));
}

export function usePickOptions() {
  const { t } = useTranslation();
  return PICKS.map((p) => ({ value: p, label: t(`pages.pools.pick.${p}`) }));
}

function usePoolOptions() {
  const { data } = useQuery({
    queryKey: keys.pools('pools'),
    queryFn: () => poolsApi.pools.list(),
  });
  return (data?.success ? (data.obj ?? []) : []).map((p) => ({
    value: p.id,
    label: p.name,
  }));
}

export function TunnelsTab() {
  const { t } = useTranslation();
  const p = (k: string) => t(`pages.pools.${k}`);
  const { data } = useQuery({
    queryKey: keys.pools('tunnel-status'),
    queryFn: () => poolsApi.tunnelStatus(),
    refetchInterval: 10000,
  });
  const status = data?.success ? (data.obj ?? {}) : {};
  const wg = (v: Values) => v.type === 'wireguard';
  const fields: FieldDef[] = [
    { name: 'name', label: p('f.name'), kind: 'text', required: true },
    {
      name: 'type',
      label: p('f.type'),
      tip: p('tip.type'),
      kind: 'select',
      options: ['sit', 'gre', 'ip6gre', 'wireguard', 'none'].map((v) => ({
        value: v,
        label: v,
      })),
    },
    { name: 'enable', label: t('enable'), kind: 'switch' },
    {
      name: 'remote',
      label: p('f.remote'),
      tip: p('tip.remote'),
      kind: 'text',
    },
    { name: 'local', label: p('f.local'), kind: 'text' },
    { name: 'innerLocal', label: p('f.innerLocal'), kind: 'text' },
    { name: 'innerRemote', label: p('f.innerRemote'), kind: 'text' },
    {
      name: 'prefixes',
      label: p('f.prefixes'),
      tip: p('tip.prefixes'),
      kind: 'lines',
    },
    { name: 'mtu', label: 'MTU', kind: 'number' },
    { name: 'ttl', label: 'TTL', kind: 'number' },
    {
      name: 'wgPrivateKey',
      label: p('f.wgPrivateKey'),
      kind: 'secret',
      show: wg,
    },
    {
      name: 'wgPeerPublicKey',
      label: p('f.wgPeerPublicKey'),
      kind: 'text',
      show: wg,
    },
    {
      name: 'updateUrl',
      label: p('f.updateUrl'),
      tip: p('tip.updateUrl'),
      kind: 'text',
    },
    { name: 'updateSecret', label: p('f.updateSecret'), kind: 'secret' },
  ];
  return (
    <CrudTab<Ipv6Tunnel>
      kind="tunnels"
      intro={p('intro.tunnels')}
      api={poolsApi.tunnels}
      fields={fields}
      blank={{ type: 'sit', enable: true, local: 'auto', mtu: 1480, ttl: 255 }}
      toForm={(r) => ({
        ...r,
        prefixes: fromLines(r.prefixes),
        wgPrivateKey: '',
        updateSecret: '',
      })}
      fromForm={(v) => ({
        name: String(v.name ?? ''),
        type: String(v.type ?? 'sit'),
        enable: Boolean(v.enable),
        remote: String(v.remote ?? ''),
        local: String(v.local ?? 'auto'),
        innerLocal: String(v.innerLocal ?? ''),
        innerRemote: String(v.innerRemote ?? ''),
        prefixes: toLines(v.prefixes),
        mtu: num(v.mtu),
        ttl: num(v.ttl),
        wgPeerPublicKey: String(v.wgPeerPublicKey ?? ''),
        updateUrl: String(v.updateUrl ?? ''),
        ...(v.wgPrivateKey ? { wgPrivateKey: String(v.wgPrivateKey) } : {}),
        ...(v.updateSecret ? { updateSecret: String(v.updateSecret) } : {}),
      })}
      columns={[
        { title: p('f.name'), dataIndex: 'name' },
        { title: p('f.type'), dataIndex: 'type' },
        { title: p('f.remote'), dataIndex: 'remote' },
        {
          title: t('status'),
          key: 'state',
          render: (_: unknown, r: Ipv6Tunnel) => {
            const s = status[String(r.id)];
            if (!s) return <Tag>{p('state.off')}</Tag>;
            const color = s.state === 'up' ? 'green' : s.state === 'error' ? 'red' : 'gold';
            return (
              <Tag color={color} title={s.detail}>
                {p(`state.${s.state}`)}
              </Tag>
            );
          },
        },
      ]}
    />
  );
}

export function PoolsTab() {
  const { t } = useTranslation();
  const p = (k: string) => t(`pages.pools.${k}`);
  const fields: FieldDef[] = [
    { name: 'name', label: p('f.name'), kind: 'text', required: true },
    {
      name: 'items',
      label: p('f.items'),
      tip: p('tip.items'),
      kind: 'lines',
      required: true,
    },
    {
      name: 'ban6',
      label: p('f.ban6'),
      tip: p('tip.ban'),
      kind: 'select',
      options: [64, 56, 48].map((v) => ({ value: v, label: `/${v}` })),
    },
    {
      name: 'ban4',
      label: p('f.ban4'),
      kind: 'select',
      options: [32, 24].map((v) => ({ value: v, label: `/${v}` })),
    },
    {
      name: 'canonical6',
      label: p('f.canonical6'),
      tip: p('tip.canonical'),
      kind: 'text',
    },
    { name: 'canonical4', label: p('f.canonical4'), kind: 'text' },
  ];
  return (
    <CrudTab<AddressPool>
      kind="pools"
      intro={p('intro.pools')}
      api={poolsApi.pools}
      fields={fields}
      blank={{ ban6: 64, ban4: 32 }}
      toForm={(r) => ({
        ...r,
        items: (r.items ?? [])
          .map((i) => (i.source === 'tunnel' ? `tunnel:${i.tunnelId}` : i.prefix))
          .join('\n'),
      })}
      fromForm={(v) => ({
        name: String(v.name ?? ''),
        ban6: num(v.ban6) || 64,
        ban4: num(v.ban4) || 32,
        canonical6: String(v.canonical6 ?? ''),
        canonical4: String(v.canonical4 ?? ''),
        items: toLines(v.items).map((l) =>
          l.startsWith('tunnel:')
            ? { source: 'tunnel', tunnelId: Number(l.slice(7)) }
            : { source: 'static', prefix: l },
        ),
      })}
      columns={[
        { title: p('f.name'), dataIndex: 'name' },
        {
          title: p('f.items'),
          key: 'items',
          render: (_: unknown, r: AddressPool) =>
            (r.items ?? [])
              .map((i) => (i.source === 'tunnel' ? `tunnel:${i.tunnelId}` : i.prefix))
              .join(', '),
        },
        { title: p('f.canonical6'), dataIndex: 'canonical6' },
      ]}
    />
  );
}

export function LanesTab() {
  const { t } = useTranslation();
  const p = (k: string) => t(`pages.pools.${k}`);
  const pools = usePoolOptions();
  const laneOptions = useLaneOptions();
  const [msg, holder] = message.useMessage();
  const { data } = useQuery({
    queryKey: keys.pools('lane-stats'),
    queryFn: () => poolsApi.laneStats(),
    refetchInterval: 10000,
  });
  const stats = data?.success ? (data.obj ?? {}) : {};
  const clientRange = (v: Values) => v.lane === 'mirror' || v.lane === 'spray';
  const fields: FieldDef[] = [
    {
      name: 'inboundId',
      label: p('f.inbound'),
      kind: 'number',
      required: true,
    },
    {
      name: 'lane',
      label: p('f.lane'),
      tip: p('tip.lane'),
      kind: 'select',
      options: laneOptions,
    },
    {
      name: 'poolId',
      label: p('f.pool'),
      kind: 'select',
      options: pools,
      required: true,
    },
    { name: 'enable', label: t('enable'), kind: 'switch' },
    {
      name: 'portStart',
      label: p('f.portStart'),
      tip: p('tip.portRange'),
      kind: 'number',
    },
    { name: 'portEnd', label: p('f.portEnd'), kind: 'number' },
    {
      name: 'clientPortStart',
      label: p('f.clientPortStart'),
      tip: p('tip.clientPortRange'),
      kind: 'number',
      show: clientRange,
    },
    {
      name: 'clientPortEnd',
      label: p('f.clientPortEnd'),
      kind: 'number',
      show: clientRange,
    },
    {
      name: 'addrs',
      label: p('f.addrs'),
      tip: p('tip.sizing'),
      kind: 'number',
    },
    { name: 'ports', label: p('f.ports'), kind: 'number' },
    {
      name: 'clientPorts',
      label: p('f.clientPorts'),
      kind: 'number',
      show: clientRange,
    },
    { name: 'clients', label: p('f.clients'), kind: 'number' },
    {
      name: 'epochPeriod',
      label: p('f.epochPeriod'),
      tip: p('tip.epochPeriod'),
      kind: 'number',
    },
  ];
  return (
    <>
      {holder}
      <CrudTab<InboundLane>
        kind="lanes"
        intro={p('intro.lanes')}
        api={poolsApi.lanes}
        fields={fields}
        blank={{ lane: 'hop', enable: true }}
        toForm={(r) => ({ ...r })}
        fromForm={(v) => ({
          inboundId: num(v.inboundId),
          lane: String(v.lane ?? 'hop'),
          poolId: num(v.poolId),
          enable: Boolean(v.enable),
          portStart: num(v.portStart),
          portEnd: num(v.portEnd),
          clientPortStart: num(v.clientPortStart),
          clientPortEnd: num(v.clientPortEnd),
          addrs: num(v.addrs),
          ports: num(v.ports),
          clientPorts: num(v.clientPorts),
          clients: num(v.clients),
          epochPeriod: num(v.epochPeriod),
        })}
        columns={[
          { title: p('f.inbound'), dataIndex: 'inboundId' },
          { title: p('f.lane'), dataIndex: 'lane' },
          {
            title: p('f.pool'),
            dataIndex: 'poolId',
            render: (id: number) => pools.find((o) => o.value === id)?.label ?? id,
          },
          {
            title: p('f.portStart'),
            key: 'ports',
            render: (_: unknown, r: InboundLane) => `${r.portStart}-${r.portEnd}`,
          },
          { title: 'Epoch', dataIndex: 'epoch' },
          {
            title: p('col.epochNow'),
            key: 'epochNow',
            render: (_: unknown, r: InboundLane) => stats[String(r.id)]?.epoch ?? '',
          },
          {
            title: t('status'),
            key: 'state',
            render: (_: unknown, r: InboundLane) => {
              const st = stats[String(r.id)];
              if (st?.state === 'error')
                return (
                  <Tag color="red" title={st.error}>
                    {p('state.error')}
                  </Tag>
                );
              return (
                <Tag color={st?.state === 'up' ? 'green' : undefined}>
                  {st?.state === 'up' ? p('state.up') : p('state.off')}
                </Tag>
              );
            },
          },
          {
            title: p('col.packets'),
            key: 'packets',
            render: (_: unknown, r: InboundLane) => stats[String(r.id)]?.packets ?? 0,
          },
          {
            title: p('col.bytes'),
            key: 'bytes',
            render: (_: unknown, r: InboundLane) =>
              SizeFormatter.sizeFormat(stats[String(r.id)]?.bytes ?? 0),
          },
          {
            title: p('col.conntrack'),
            key: 'conntrack',
            render: (_: unknown, r: InboundLane) => {
              const st = stats[String(r.id)];
              if (!st?.conntrackEstimate) return '';
              const tip = st.conntrackMax
                ? t('pages.pools.tip.conntrackMax', {
                    n: st.conntrackEstimate,
                    max: st.conntrackMax,
                  })
                : t('pages.pools.tip.conntrack', { n: st.conntrackEstimate });
              return (
                <Tooltip title={tip}>
                  <Tag
                    color={
                      st.conntrackMax && st.conntrackEstimate > st.conntrackMax / 2
                        ? 'orange'
                        : undefined
                    }
                  >
                    {`~${st.conntrackEstimate}`}
                  </Tag>
                </Tooltip>
              );
            },
          },
        ]}
        rowActions={(r, reload) => (
          <Button
            size="small"
            onClick={() =>
              void poolsApi.rotate(r.id).then((res) => {
                if (!res.success && res.msg) void msg.error(res.msg);
                reload();
              })
            }
          >
            {p('rotate')}
          </Button>
        )}
      />
    </>
  );
}

export function ProfilesTab() {
  const { t } = useTranslation();
  const p = (k: string) => t(`pages.pools.${k}`);
  const pools = usePoolOptions();
  const laneOptions = useLaneOptions();
  const pickOptions = usePickOptions();
  const fields: FieldDef[] = [
    { name: 'name', label: p('f.name'), kind: 'text', required: true },
    {
      name: 'lane',
      label: p('f.lane'),
      tip: p('tip.lane'),
      kind: 'select',
      options: laneOptions,
    },
    {
      name: 'pick',
      label: p('f.pick'),
      tip: p('tip.pick'),
      kind: 'select',
      options: pickOptions,
    },
    {
      name: 'intervalSec',
      label: p('f.interval'),
      tip: p('tip.interval'),
      kind: 'text',
      show: (v) => v.pick === 'interval',
    },
    { name: 'n', label: p('f.n'), tip: p('tip.n'), kind: 'number' },
    { name: 'poolId', label: p('f.pool'), kind: 'select', options: pools },
    { name: 'inboundId', label: p('f.inbound'), kind: 'number' },
    { name: 'nodeId', label: p('f.node'), tip: p('tip.node'), kind: 'number' },
    {
      name: 'addrs',
      label: p('f.addrs'),
      tip: p('tip.sizing'),
      kind: 'number',
    },
    { name: 'ports', label: p('f.ports'), kind: 'number' },
    { name: 'clientPorts', label: p('f.clientPorts'), kind: 'number' },
  ];
  return (
    <CrudTab<SprayProfile>
      kind="profiles"
      intro={p('intro.profiles')}
      api={poolsApi.profiles}
      fields={fields}
      blank={{ lane: 'hop', pick: 'session', n: 3 }}
      toForm={(r) => ({ ...r, nodeId: r.nodeId ?? 0 })}
      fromForm={(v) => ({
        name: String(v.name ?? ''),
        lane: String(v.lane ?? 'hop'),
        pick: String(v.pick ?? 'session'),
        intervalSec: String(v.intervalSec ?? ''),
        n: num(v.n),
        poolId: num(v.poolId),
        inboundId: num(v.inboundId),
        nodeId: num(v.nodeId) || null,
        addrs: num(v.addrs),
        ports: num(v.ports),
        clientPorts: num(v.clientPorts),
      })}
      columns={[
        { title: p('f.name'), dataIndex: 'name' },
        { title: p('f.lane'), dataIndex: 'lane' },
        { title: p('f.pick'), dataIndex: 'pick' },
        {
          title: p('f.pool'),
          dataIndex: 'poolId',
          render: (id: number) => pools.find((o) => o.value === id)?.label ?? id,
        },
      ]}
    />
  );
}
