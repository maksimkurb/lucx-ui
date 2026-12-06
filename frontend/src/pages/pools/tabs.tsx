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
import { poolsApi, type LaneTarget } from '@/api/pools';
import { useInboundOptions } from '@/api/queries/useInboundOptions';
import type { InboundOption } from '@/schemas/client';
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
  return LANES.map((l) => ({
    value: l,
    label: t(`pages.pools.lane.${l}`),
    desc: t(`pages.pools.laneDesc.${l}`),
  }));
}

export function usePickOptions() {
  const { t } = useTranslation();
  return PICKS.map((p) => ({
    value: p,
    label: t(`pages.pools.pick.${p}`),
    desc: t(`pages.pools.pickDesc.${p}`),
  }));
}

// poolsText resolves a pages.pools key; {ip} and {secret} are literal URL placeholders in two tips.
export function usePoolsText() {
  const { t } = useTranslation();
  return (k: string) => t(`pages.pools.${k}`, { ip: '{ip}', secret: '{secret}' });
}

// inboundLabel is how a local inbound is named in the pickers: "#3 main (awg:51820)".
export function inboundLabel(
  o: Pick<InboundOption, 'id' | 'remark' | 'protocol' | 'port'>,
): string {
  const where = [o.protocol, o.port].filter((x) => x !== undefined && x !== '').join(':');
  return `#${o.id}${o.remark ? ` ${o.remark}` : ''}${where ? ` (${where})` : ''}`;
}

// useLocalInboundOptions lists the inbounds of this panel (not of nodes) for a select.
export function useLocalInboundOptions() {
  const { data } = useInboundOptions();
  return (data ?? [])
    .filter((o) => o.nodeId == null)
    .map((o) => ({ value: o.id, label: inboundLabel(o) }));
}

// A lane target is the profile's nodeId/inboundId plus its lane; poolId is left 0 because a
// node's pool ids are not this panel's and the lane already names its pool.
export function targetKey(nodeId: number | null | undefined, inboundId: number, lane: string) {
  return `${nodeId || 0}:${inboundId}:${lane}`;
}

export function parseTargetKey(key: unknown) {
  const [node, inbound, lane] = String(key ?? '').split(':');
  if (!inbound || !lane) return null;
  return {
    nodeId: Number(node) || null,
    inboundId: Number(inbound),
    lane,
  };
}

export function targetLabel(t: LaneTarget): string {
  const where =
    t.nodeId == null
      ? inboundLabel({ id: t.inboundId, remark: t.remark, port: t.port })
      : `${t.nodeName}: #${t.inboundId} (${t.port})`;
  return `${where} - ${t.lane}${t.poolName ? ` - ${t.poolName}` : ''}`;
}

// targetOptionFor returns the select option of a profile's stored target, which stays valid
// in the list even if its node is offline and the lane is missing from the targets.
function storedTargetLabel(p: Pick<SprayProfile, 'nodeId' | 'inboundId' | 'lane'>): string {
  return `${p.nodeId ? `node ${p.nodeId}: ` : ''}#${p.inboundId} - ${p.lane}`;
}

export function profileHasTarget(p: Pick<SprayProfile, 'inboundId'>): boolean {
  return p.inboundId > 0;
}

export function profileToForm(r: SprayProfile): Values {
  return {
    ...r,
    target: profileHasTarget(r) ? targetKey(r.nodeId, r.inboundId, r.lane) : undefined,
  };
}

export function profileFromForm(v: Values): Partial<SprayProfile> {
  const t = parseTargetKey(v.target);
  return {
    name: String(v.name ?? ''),
    lane: t ? t.lane : String(v.lane ?? 'hop'),
    pick: String(v.pick ?? 'session'),
    intervalSec: String(v.intervalSec ?? ''),
    n: num(v.n),
    poolId: 0,
    inboundId: t?.inboundId ?? 0,
    nodeId: t?.nodeId ?? null,
    addrs: num(v.addrs),
    ports: num(v.ports),
    clientPorts: num(v.clientPorts),
  };
}

function useTargetOptions(extra: SprayProfile[]) {
  const { data } = useQuery({
    queryKey: keys.pools('lane-targets'),
    queryFn: () => poolsApi.laneTargets(),
  });
  const targets = data?.success ? (data.obj ?? []) : [];
  const opts = targets.map((t) => ({
    value: targetKey(t.nodeId, t.inboundId, t.lane),
    label: targetLabel(t),
  }));
  for (const r of extra) {
    if (!profileHasTarget(r)) continue;
    const value = targetKey(r.nodeId, r.inboundId, r.lane);
    if (!opts.some((o) => o.value === value)) opts.push({ value, label: storedTargetLabel(r) });
  }
  return opts;
}

const TUNNEL_TYPES = ['sit', 'gre', 'ip6gre', 'wireguard', 'none'] as const;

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
  const p = usePoolsText();
  const { data } = useQuery({
    queryKey: keys.pools('tunnel-status'),
    queryFn: () => poolsApi.tunnelStatus(),
    refetchInterval: 10000,
  });
  const status = data?.success ? (data.obj ?? {}) : {};
  const kind = (v: Values) => String(v.type ?? 'sit');
  const v4 = (v: Values) => kind(v) === 'sit' || kind(v) === 'gre';
  const v6 = (v: Values) => kind(v) === 'ip6gre';
  const wg = (v: Values) => kind(v) === 'wireguard';
  const none = (v: Values) => kind(v) === 'none';
  const linked = (v: Values) => !none(v);
  const inner = (v: Values) => v4(v) || v6(v);
  const fields: FieldDef[] = [
    {
      name: 'name',
      label: p('f.name'),
      tip: p('tip.name'),
      kind: 'text',
      required: true,
      requiredMsg: p('req.name'),
    },
    {
      name: 'type',
      label: p('f.type'),
      tip: p('tip.type'),
      kind: 'select',
      options: TUNNEL_TYPES.map((v) => ({ value: v, label: v, desc: p(`typeDesc.${v}`) })),
    },
    { name: 'enable', label: t('enable'), tip: p('tip.enable'), kind: 'switch' },
    {
      name: 'remote',
      label: p('f.remote4'),
      tip: p('tip.remote4'),
      kind: 'text',
      show: v4,
      required: true,
      requiredMsg: p('req.remote4'),
      placeholder: '203.0.113.10',
    },
    {
      name: 'remote',
      label: p('f.remote6'),
      tip: p('tip.remote6'),
      kind: 'text',
      show: v6,
      required: true,
      requiredMsg: p('req.remote6'),
      placeholder: '2001:db8:ffff::1',
    },
    {
      name: 'remote',
      label: p('f.remoteWg'),
      tip: p('tip.remoteWg'),
      kind: 'text',
      show: wg,
      required: true,
      requiredMsg: p('req.remoteWg'),
      placeholder: 'vpn.example.com:51820',
    },
    { name: 'local', label: p('f.local4'), tip: p('tip.local4'), kind: 'text', show: v4 },
    { name: 'local', label: p('f.local6'), tip: p('tip.local6'), kind: 'text', show: v6 },
    {
      name: 'innerLocal',
      label: p('f.innerLocal'),
      tip: p('tip.innerLocal'),
      kind: 'text',
      show: inner,
      placeholder: '2001:db8:1::2/64',
    },
    {
      name: 'innerLocal',
      label: p('f.innerLocalWg'),
      tip: p('tip.innerLocalWg'),
      kind: 'text',
      show: wg,
      placeholder: '2001:db8:1::2/64',
    },
    {
      name: 'innerRemote',
      label: p('f.innerRemote'),
      tip: p('tip.innerRemote'),
      kind: 'text',
      show: inner,
      placeholder: '2001:db8:1::1',
    },
    {
      name: 'innerRemote',
      label: p('f.innerRemoteWg'),
      tip: p('tip.innerRemoteWg'),
      kind: 'text',
      show: wg,
    },
    {
      name: 'wgPrivateKey',
      label: p('f.wgPrivateKey'),
      tip: p('tip.wgPrivateKey'),
      kind: 'secret',
      show: wg,
    },
    {
      name: 'wgPeerPublicKey',
      label: p('f.wgPeerPublicKey'),
      tip: p('tip.wgPeerPublicKey'),
      kind: 'text',
      show: wg,
    },
    {
      name: 'wgPresharedKey',
      label: p('f.wgPresharedKey'),
      tip: p('tip.wgPresharedKey'),
      kind: 'secret',
      show: wg,
    },
    {
      name: 'wgKeepalive',
      label: p('f.wgKeepalive'),
      tip: p('tip.wgKeepalive'),
      kind: 'number',
      show: wg,
      min: 0,
      max: 65535,
      presets: [25, 0],
    },
    {
      name: 'wgListenPort',
      label: p('f.wgListenPort'),
      tip: p('tip.wgListenPort'),
      kind: 'number',
      show: wg,
      min: 0,
      max: 65535,
    },
    {
      name: 'prefixes',
      label: p('f.prefixes'),
      tip: p('tip.prefixes'),
      kind: 'lines',
      show: linked,
      placeholder: '2001:db8:abcd::/48',
    },
    {
      name: 'prefixes',
      label: p('f.prefixesNone'),
      tip: p('tip.prefixesNone'),
      kind: 'lines',
      show: none,
      required: true,
      requiredMsg: p('req.prefixes'),
      placeholder: '2001:db8:abcd::/48',
    },
    {
      name: 'mtu',
      label: p('f.mtu'),
      tip: p('tip.mtu'),
      kind: 'number',
      show: linked,
      min: 1280,
      max: 9000,
    },
    {
      name: 'ttl',
      label: p('f.ttl'),
      tip: p('tip.ttl'),
      kind: 'number',
      show: inner,
      min: 1,
      max: 255,
    },
    {
      name: 'defaultEgress',
      label: p('f.defaultEgress'),
      tip: p('tip.defaultEgress'),
      kind: 'switch',
      show: linked,
    },
    {
      name: 'updateUrl',
      label: p('f.updateUrl'),
      tip: p('tip.updateUrl'),
      kind: 'text',
      show: v4,
      placeholder: 'https://broker.example/update?ip={ip}&key={secret}',
    },
    {
      name: 'updateSecret',
      label: p('f.updateSecret'),
      tip: p('tip.updateSecret'),
      kind: 'secret',
      show: v4,
    },
  ];
  return (
    <CrudTab<Ipv6Tunnel>
      kind="tunnels"
      intro={p('intro.tunnels')}
      doc="tunnels"
      api={poolsApi.tunnels}
      fields={fields}
      blank={{
        type: 'sit',
        enable: true,
        local: 'auto',
        mtu: 1480,
        ttl: 255,
        wgKeepalive: 25,
        wgListenPort: 0,
        defaultEgress: false,
      }}
      toForm={(r) => ({
        ...r,
        prefixes: fromLines(r.prefixes),
        wgPrivateKey: '',
        wgPresharedKey: '',
        updateSecret: '',
      })}
      fromForm={tunnelFromForm}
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
            const color =
              s.state === 'up' && !s.egress ? 'green' : s.state === 'error' ? 'red' : 'gold';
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

// tunnelFromForm sends only what the chosen type uses, so a field hidden after a type
// change cannot carry a stale value (an http update URL on a WireGuard tunnel) to the server.
export function tunnelFromForm(v: Values): Partial<Ipv6Tunnel> {
  const type = String(v.type ?? 'sit');
  const v4 = type === 'sit' || type === 'gre';
  const wg = type === 'wireguard';
  const link = type !== 'none';
  return {
    name: String(v.name ?? ''),
    type,
    enable: Boolean(v.enable),
    remote: link ? String(v.remote ?? '') : '',
    local: v4 || type === 'ip6gre' ? String(v.local || 'auto') : 'auto',
    innerLocal: link ? String(v.innerLocal ?? '') : '',
    innerRemote: link ? String(v.innerRemote ?? '') : '',
    prefixes: toLines(v.prefixes),
    mtu: link ? num(v.mtu) : 0,
    ttl: v4 || type === 'ip6gre' ? num(v.ttl) : 0,
    wgPeerPublicKey: wg ? String(v.wgPeerPublicKey ?? '') : '',
    wgKeepalive: wg ? num(v.wgKeepalive) : 0,
    wgListenPort: wg ? num(v.wgListenPort) : 0,
    defaultEgress: link ? Boolean(v.defaultEgress) : false,
    updateUrl: v4 ? String(v.updateUrl ?? '') : '',
    ...(wg && v.wgPrivateKey ? { wgPrivateKey: String(v.wgPrivateKey) } : {}),
    ...(wg && v.wgPresharedKey ? { wgPresharedKey: String(v.wgPresharedKey) } : {}),
    ...(v4 && v.updateSecret ? { updateSecret: String(v.updateSecret) } : {}),
  };
}

export function PoolsTab() {
  const p = usePoolsText();
  const fields: FieldDef[] = [
    {
      name: 'name',
      label: p('f.name'),
      tip: p('tip.name'),
      kind: 'text',
      required: true,
      requiredMsg: p('req.name'),
    },
    {
      name: 'items',
      label: p('f.items'),
      tip: p('tip.items'),
      kind: 'lines',
      required: true,
      requiredMsg: p('req.items'),
      placeholder: '2001:db8:abcd::/48',
    },
    {
      name: 'ban6',
      label: p('f.ban6'),
      tip: p('tip.ban6'),
      kind: 'number',
      min: 1,
      max: 128,
      prefix: '/',
      presets: [64, 56, 48],
    },
    {
      name: 'ban4',
      label: p('f.ban4'),
      tip: p('tip.ban4'),
      kind: 'number',
      min: 1,
      max: 32,
      prefix: '/',
      presets: [32, 24],
    },
    {
      name: 'canonical6',
      label: p('f.canonical6'),
      tip: p('tip.canonical6'),
      kind: 'text',
      placeholder: '2001:db8:abcd::1',
    },
    {
      name: 'canonical4',
      label: p('f.canonical4'),
      tip: p('tip.canonical4'),
      kind: 'text',
      placeholder: '198.51.100.2',
    },
    {
      name: 'ndpProxy',
      label: p('f.ndpProxy'),
      tip: p('tip.ndpProxy'),
      kind: 'switch',
    },
    {
      name: 'ndpIface',
      label: p('f.ndpIface'),
      tip: p('tip.ndpIface'),
      kind: 'text',
      placeholder: 'eth0',
    },
  ];
  return (
    <CrudTab<AddressPool>
      kind="pools"
      intro={p('intro.pools')}
      doc="index"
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
        ndpProxy: Boolean(v.ndpProxy),
        ndpIface: String(v.ndpIface ?? '').trim(),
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
  const p = usePoolsText();
  const pools = usePoolOptions();
  const inbounds = useLocalInboundOptions();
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
      tip: p('tip.inbound'),
      kind: 'select',
      options: inbounds,
      required: true,
      requiredMsg: p('req.inbound'),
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
      tip: p('tip.pool'),
      kind: 'select',
      options: pools,
      required: true,
      requiredMsg: p('req.pool'),
    },
    { name: 'enable', label: t('enable'), tip: p('tip.enable'), kind: 'switch' },
    {
      name: 'portStart',
      label: p('f.portStart'),
      tip: p('tip.portStart'),
      kind: 'number',
      min: 1,
      max: 65535,
    },
    {
      name: 'portEnd',
      label: p('f.portEnd'),
      tip: p('tip.portEnd'),
      kind: 'number',
      min: 1,
      max: 65535,
    },
    {
      name: 'clientPortStart',
      label: p('f.clientPortStart'),
      tip: p('tip.clientPortStart'),
      kind: 'number',
      show: clientRange,
      min: 1,
      max: 65535,
    },
    {
      name: 'clientPortEnd',
      label: p('f.clientPortEnd'),
      tip: p('tip.clientPortEnd'),
      kind: 'number',
      show: clientRange,
      min: 1,
      max: 65535,
    },
    { name: 'addrs', label: p('f.addrs'), tip: p('tip.addrs'), kind: 'number', min: 0 },
    { name: 'ports', label: p('f.ports'), tip: p('tip.ports'), kind: 'number', min: 0 },
    {
      name: 'clientPorts',
      label: p('f.clientPorts'),
      tip: p('tip.clientPorts'),
      kind: 'number',
      show: clientRange,
      min: 0,
    },
    { name: 'clients', label: p('f.clients'), tip: p('tip.clients'), kind: 'number', min: 0 },
    {
      name: 'epochPeriod',
      label: p('f.epochPeriod'),
      tip: p('tip.epochPeriod'),
      kind: 'number',
      min: 0,
    },
  ];
  return (
    <>
      {holder}
      <CrudTab<InboundLane>
        kind="lanes"
        intro={p('intro.lanes')}
        doc="lanes"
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
          {
            title: p('f.inbound'),
            dataIndex: 'inboundId',
            render: (id: number) => inbounds.find((o) => o.value === id)?.label ?? `#${id}`,
          },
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
            title: p('installDiag'),
            key: 'diag',
            render: (_: unknown, r: InboundLane) => {
              const st = stats[String(r.id)];
              if (!st?.sets || !st.stages) return '';
              const req = st.sets.seen_req ?? 0;
              const rep = st.sets.seen_rep ?? 0;
              return t('pages.pools.diagSummary', { req, rep });
            },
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
  const p = usePoolsText();
  const { data: profData } = useQuery({
    queryKey: keys.pools('profiles'),
    queryFn: () => poolsApi.profiles.list(),
  });
  const targets = useTargetOptions(profData?.success ? (profData.obj ?? []) : []);
  const laneOptions = useLaneOptions();
  const pickOptions = usePickOptions();
  const fields: FieldDef[] = [
    {
      name: 'name',
      label: p('f.name'),
      tip: p('tip.name'),
      kind: 'text',
      required: true,
      requiredMsg: p('req.name'),
    },
    {
      name: 'lane',
      label: p('f.lane'),
      tip: p('tip.lane'),
      kind: 'select',
      options: laneOptions,
      show: (v) => !v.target,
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
      placeholder: '30',
      show: (v) => v.pick === 'interval',
    },
    { name: 'n', label: p('f.n'), tip: p('tip.n'), kind: 'number', min: 0, max: 64 },
    {
      name: 'target',
      label: p('f.target'),
      tip: p('tip.target'),
      kind: 'select',
      options: targets,
      optional: true,
    },
    { name: 'addrs', label: p('f.addrs'), tip: p('tip.addrs'), kind: 'number', min: 0 },
    { name: 'ports', label: p('f.ports'), tip: p('tip.ports'), kind: 'number', min: 0 },
    {
      name: 'clientPorts',
      label: p('f.clientPorts'),
      tip: p('tip.clientPorts'),
      kind: 'number',
      min: 0,
    },
  ];
  return (
    <CrudTab<SprayProfile>
      kind="profiles"
      intro={p('intro.profiles')}
      doc="index"
      api={poolsApi.profiles}
      fields={fields}
      blank={{ lane: 'hop', pick: 'session', n: 3 }}
      toForm={profileToForm}
      fromForm={profileFromForm}
      columns={[
        { title: p('f.name'), dataIndex: 'name' },
        { title: p('f.lane'), dataIndex: 'lane' },
        { title: p('f.pick'), dataIndex: 'pick' },
        {
          title: p('f.target'),
          key: 'target',
          render: (_: unknown, r: SprayProfile) => {
            if (!profileHasTarget(r)) return '—';
            const value = targetKey(r.nodeId, r.inboundId, r.lane);
            return targets.find((o) => o.value === value)?.label ?? storedTargetLabel(r);
          },
        },
      ]}
    />
  );
}
