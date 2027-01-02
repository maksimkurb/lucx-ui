// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { z } from 'zod';

import { HttpUtil, Msg } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';
import {
  AddressPoolSchema,
  InboundLaneSchema,
  Ipv6TunnelSchema,
  SprayProfileSchema,
} from '@/generated/zod';
import type {
  AddressPool,
  InboundLane,
  Ipv6Tunnel,
  LaneLive,
  SprayProfile,
} from '@/generated/types';

// JSON_HEADERS is load-bearing on every POST (lucx.69 lesson).
const JSON_HEADERS = { headers: { 'Content-Type': 'application/json' } };

export interface Resource<T> {
  list: () => Promise<Msg<T[]>>;
  add: (data: Partial<T>) => Promise<Msg<T>>;
  update: (id: number, data: Partial<T>) => Promise<Msg<T>>;
  del: (id: number) => Promise<Msg<unknown>>;
}

function resource<T>(base: string, schema: z.ZodType<T>): Resource<T> {
  return {
    list: async () => {
      const raw = await HttpUtil.get<T[]>(`${base}/list`, undefined, {
        silent: true,
      });
      return parseMsg(raw, z.array(schema), `${base}/list`) as Msg<T[]>;
    },
    add: (data) => HttpUtil.post<T>(`${base}/add`, data, JSON_HEADERS),
    update: (id, data) => HttpUtil.post<T>(`${base}/update/${id}`, data, JSON_HEADERS),
    del: (id) => HttpUtil.post(`${base}/del/${id}`, {}, JSON_HEADERS),
  };
}

export interface TunnelStatus {
  state: 'waiting' | 'up' | 'error';
  detail: string;
  since: string;
  localV4?: string;
  egress?: string;
}

export interface SprayRulesRequest {
  laneId: number;
  format: 'openwrt' | 'nft' | 'iptables';
  v6: boolean;
  pick: string;
  intervalSec: number;
  intervalMaxSec?: number;
  wanDev: string;
  clientListen: number;
  s4: number;
  fetchUrl: string;
  subId?: string;
}

export interface SprayRulesBundle {
  nft: string;
  fallback: string;
  files: { path: string; content: string; exec: boolean }[];
  notes: string[];
  install?: string;
  installWget?: string;
}

export interface LaneStat {
  state: 'up' | 'error' | 'off';
  error?: string;
  packets: number;
  bytes: number;
  epoch: number;
  conntrackEstimate?: number;
  conntrackMax?: number;
  stages?: Record<string, { packets: number; bytes: number }>;
  sets?: Record<string, number>;
}

export interface HostPlanRow {
  profileId: number;
  inboundId: number;
  prefixes: string[];
  ban6: number;
  ban4: number;
  canonical6: string;
  canonical4: string;
  portStart: number;
  portEnd: number;
  n: number;
}

// LaneTarget is a lane an AWG outbound can point at; nodeId null means this panel.
export interface SprayDiag {
  ok: boolean;
  requests: number;
  succeeded: number;
  clientPool: boolean;
  stages: Record<string, { packets: number; bytes: number }>;
  sets: Record<string, number>;
  rules: boolean;
  error?: string;
}

export interface LaneTarget {
  nodeId: number | null;
  nodeName: string;
  inboundId: number;
  port: number;
  remark: string;
  lane: string;
  poolId: number;
  poolName: string;
}

export const poolsApi = {
  laneTargets: (): Promise<Msg<LaneTarget[]>> =>
    HttpUtil.get('/panel/api/inbound-lanes/targets', undefined, { silent: true }),
  hostPlans: (): Promise<Msg<HostPlanRow[]>> =>
    HttpUtil.get('/panel/api/spray-profiles/host-plans', undefined, { silent: true }),
  tunnels: resource<Ipv6Tunnel>('/panel/api/ip6tunnels', Ipv6TunnelSchema),
  pools: resource<AddressPool>('/panel/api/address-pools', AddressPoolSchema),
  lanes: resource<InboundLane>('/panel/api/inbound-lanes', InboundLaneSchema),
  profiles: resource<SprayProfile>('/panel/api/spray-profiles', SprayProfileSchema),
  tunnelStatus: (): Promise<Msg<Record<string, TunnelStatus>>> =>
    HttpUtil.get('/panel/api/ip6tunnels/status', undefined, { silent: true }),
  laneStats: (): Promise<Msg<Record<string, LaneStat>>> =>
    HttpUtil.get('/panel/api/inbound-lanes/stats', undefined, { silent: true }),
  laneLive: (id: number, since: number): Promise<Msg<LaneLive>> =>
    HttpUtil.get(`/panel/api/inbound-lanes/live/${id}`, { since }, { silent: true }),
  laneErrors: (): Promise<Msg<Record<string, string>>> =>
    HttpUtil.get('/panel/api/inbound-lanes/status', undefined, {
      silent: true,
    }),
  rotate: (id: number): Promise<Msg<InboundLane>> =>
    HttpUtil.post(`/panel/api/inbound-lanes/rotate/${id}`, {}, JSON_HEADERS),
  rules: (req: SprayRulesRequest): Promise<Msg<SprayRulesBundle>> =>
    HttpUtil.post('/panel/api/spray/rules', req, JSON_HEADERS),
  sprayTest: (id: number): Promise<Msg<SprayDiag>> =>
    HttpUtil.post(`/panel/api/awg-outbounds/test-spray/${id}`, {}, JSON_HEADERS),
};
