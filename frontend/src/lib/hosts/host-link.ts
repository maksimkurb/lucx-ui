import { isCIDR, MAX_RANDOM_CIDR_COUNT, randomIPsFromCIDR } from '@/lib/hosts/host-cidr';
import { type PoolSpec, pickPoolAddresses } from '@/lib/hosts/pool-pick';
import type {
  ExternalProxyEntry,
  ExternalProxyForceTls,
} from '@/schemas/protocols/stream/external-proxy';
import type { HostFormValues, HostRecord } from '@/schemas/api/host';
import type { Inbound } from '@/schemas/api/inbound';
import { resolveAddr } from '@/lib/xray/inbound-link';

// The subset of a host that affects its share link. Mirrors the fields the
// backend's hostToExternalProxyMap reads.
export type HostLinkInput = Pick<
  HostFormValues,
  | 'security'
  | 'address'
  | 'port'
  | 'remark'
  | 'sni'
  | 'alpn'
  | 'fingerprint'
  | 'pinnedPeerCertSha256'
  | 'verifyPeerCertByName'
  | 'echConfigList'
  | 'cipherSuites'
  | 'overrideSniFromAddress'
  | 'keepSniBlank'
  | 'vlessRoute'
  | 'allowInsecure'
>;

// hostToExternalProxyEntry projects a host onto the ExternalProxyEntry shape the
// share-link preview generators already understand — the frontend mirror of the
// backend's hostToExternalProxyMap. security "reality"/"same" keep the inbound's
// base TLS (forceTls "same"); the preview falls back to port 443 when the host
// inherits the inbound port (port 0).
export function hostToExternalProxyEntry(host: HostLinkInput): ExternalProxyEntry {
  const forceTls = host.security === 'tls' || host.security === 'none' ? host.security : 'same';

  let sni: string | undefined;
  if (host.keepSniBlank) {
    sni = undefined;
  } else if (host.overrideSniFromAddress) {
    sni = host.address || undefined;
  } else {
    sni = host.sni || undefined;
  }

  return {
    forceTls,
    dest: host.address || '',
    port: host.port && host.port > 0 ? host.port : 443,
    remark: host.remark || '',
    sni,
    fingerprint: host.fingerprint,
    alpn: host.alpn && host.alpn.length > 0 ? host.alpn : undefined,
    pinnedPeerCertSha256:
      host.pinnedPeerCertSha256 && host.pinnedPeerCertSha256.length > 0
        ? host.pinnedPeerCertSha256
        : undefined,
    verifyPeerCertByName: host.verifyPeerCertByName || undefined,
    echConfigList: host.echConfigList || undefined,
    cipherSuites: host.cipherSuites || undefined,
    vlessRoute: host.vlessRoute || undefined,
    allowInsecure: host.allowInsecure || undefined,
  };
}

function splitAdvertisedHost(value: string): [string, number | null] {
  const host = value.trim();
  if (host.split(':').length > 2 && !host.includes('[')) {
    return [host, null];
  }
  const lastColon = host.lastIndexOf(':');
  if (lastColon !== -1 && lastColon < host.length - 1) {
    const portStr = host.slice(lastColon + 1);
    if (/^\d+$/.test(portStr)) {
      const port = Number(portStr);
      if (port >= 1 && port <= 65535) {
        let addr = host.slice(0, lastColon);
        if (addr.startsWith('[') && addr.endsWith(']')) {
          addr = addr.slice(1, -1);
        }
        return [addr, port];
      }
      // Strip an invalid `:0` suffix so it does not leak into the hostname;
      // the caller falls back to record.port or inboundPort.
      if (port === 0) {
        let addr = host.slice(0, lastColon);
        if (addr.startsWith('[') && addr.endsWith(']')) {
          addr = addr.slice(1, -1);
        }
        return [addr, null];
      }
    }
  }
  let addr = host;
  if (addr.startsWith('[') && addr.endsWith(']')) {
    addr = addr.slice(1, -1);
  }
  return [addr, null];
}

function randomSni(snis: string[]): string {
  return snis[Math.floor(Math.random() * snis.length)] ?? '';
}

// The SNI one endpoint advertises before the address and blank overrides: the group's shared
// pick, a fresh random entry of a multi-SNI pool, or the single SNI.
function poolSni(record: HostRecord, shared: string | undefined): string | undefined {
  if (shared) return shared;
  const snis = (record.snis ?? []).filter((s) => s.trim() !== '');
  return snis.length > 1 ? randomSni(snis) : record.sni || undefined;
}

export interface HostEndpoint {
  dest: string;
  port: number;
  remark: string;
  forceTls: ExternalProxyForceTls;
  sni?: string;
  alpn?: string[];
  allowInsecure?: boolean;
  fingerprint?: string;
  cipherSuites?: string;
  pinnedPeerCertSha256?: string[];
  verifyPeerCertByName?: string;
  echConfigList?: string;
  vlessRoute?: string;
  hostHeader?: string;
  path?: string;
}

// endpointForceTls mirrors the backend hostToExternalProxyMap: tls/none force
// the link security, reality/same keep the inbound's base TLS.
function endpointForceTls(security: string | undefined): ExternalProxyForceTls {
  return security === 'tls' || security === 'none' ? security : 'same';
}

// What a host's spray profile resolves to: its hop lane and the pool behind it.
export interface PoolHostPlan {
  spec: PoolSpec;
  portStart: number;
  portEnd: number;
  n: number;
}

export interface PoolHostContext {
  plan(record: HostRecord, inboundId: number): PoolHostPlan | undefined;
  v4First?: boolean;
}

// The context the pools hook fills in, so every link and QR builder expands pool hosts without each
// caller passing it along.
let activePools: PoolHostContext | undefined;

export function setActivePoolHostContext(ctx: PoolHostContext | undefined): void {
  activePools = ctx;
}

const POOL_FALLBACK_N = 2;

// Mirrors the backend poolHostEndpoints: the requester's family first, the other as a fallback.
function poolEndpoints(record: HostRecord, plan: PoolHostPlan, v4First: boolean): HostEndpoint[] {
  const snis = (record.snis ?? []).filter((s) => s.trim() !== '');
  const shared = record.sniSharedRandom && snis.length > 1 ? randomSni(snis) : undefined;
  const families = v4First ? [false, true] : [true, false];
  const out: HostEndpoint[] = [];
  families.forEach((v6, i) => {
    const prefixes = plan.spec.prefixes.filter((p) => p.includes(':') === v6);
    if (prefixes.length === 0) return;
    const count = i === 0 ? plan.n : Math.min(plan.n, POOL_FALLBACK_N);
    for (const dest of pickPoolAddresses({ ...plan.spec, prefixes }, count)) {
      const port = plan.portStart + Math.floor(Math.random() * (plan.portEnd - plan.portStart + 1));
      const ep: HostEndpoint = {
        dest,
        port,
        remark: '',
        forceTls: endpointForceTls(record.security),
      };
      const sni = record.overrideSniFromAddress ? dest : poolSni(record, shared);
      if (!record.keepSniBlank && sni) ep.sni = sni;
      if (record.alpn && record.alpn.length > 0) ep.alpn = record.alpn;
      if (record.allowInsecure) ep.allowInsecure = true;
      out.push(ep);
    }
  });
  return out.map((ep, idx) => ({
    ...ep,
    remark: out.length > 1 ? `${record.remark ?? ''} - ${idx + 1}` : (record.remark ?? ''),
  }));
}

// hostEndpointsFor mirrors the backend hostEndpoints + hostToExternalProxyMap:
// enabled Hosts of that sub type only; a blank address or port inherits the inbound's.
export function hostEndpointsFor(
  records: HostRecord[],
  inboundId: number,
  inboundPort: number,
  defaultDest: string,
  subType: 'raw' | 'clash' = 'raw',
  poolsArg?: PoolHostContext,
): HostEndpoint[] {
  const pools = poolsArg ?? activePools;
  const endpoints: HostEndpoint[] = [];
  for (const record of records) {
    if (
      record.isDisabled ||
      !record.inboundIds.includes(inboundId) ||
      record.excludeFromSubTypes?.includes(subType)
    ) {
      continue;
    }
    const plan = record.sprayProfileId && pools ? pools.plan(record, inboundId) : undefined;
    const forceTls = endpointForceTls(record.security);
    const snis = (record.snis ?? []).filter((s) => s.trim() !== '');
    const shared = record.sniSharedRandom && snis.length > 1 ? randomSni(snis) : undefined;

    const fillEndpoint = (endpoint: HostEndpoint) => {
      endpoint.forceTls = forceTls;
      if (record.fingerprint) endpoint.fingerprint = record.fingerprint;
      if (record.cipherSuites) endpoint.cipherSuites = record.cipherSuites;
      if (record.pinnedPeerCertSha256 && record.pinnedPeerCertSha256.length > 0) {
        endpoint.pinnedPeerCertSha256 = record.pinnedPeerCertSha256;
      }
      if (record.verifyPeerCertByName) endpoint.verifyPeerCertByName = record.verifyPeerCertByName;
      if (record.echConfigList) endpoint.echConfigList = record.echConfigList;
      if (record.vlessRoute) endpoint.vlessRoute = record.vlessRoute;
      if (record.hostHeader) endpoint.hostHeader = record.hostHeader;
      if (record.path) endpoint.path = record.path;
      endpoints.push(endpoint);
    };

    if (plan) {
      poolEndpoints(record, plan, pools?.v4First ?? false).forEach(fillEndpoint);
      continue;
    }
    for (const value of record.hosts) {
      const [address, explicitPort] = splitAdvertisedHost(value);
      // Port precedence: explicit address suffix first (even when it equals
      // inboundPort), then the host record's port, then the inbound's own port.
      const fallbackPort = record.port && record.port > 0 ? record.port : inboundPort;
      const port = explicitPort ?? fallbackPort;
      const dest = address || defaultDest;
      if (isCIDR(dest)) {
        const count = Math.min(Math.max(record.randomCount ?? 1, 1), MAX_RANDOM_CIDR_COUNT);
        const ips = randomIPsFromCIDR(dest, count);
        if (ips.length > 0) {
          for (let i = 0; i < ips.length; i++) {
            const ip = ips[i]!;
            let remark = record.remark ?? '';
            if (ips.length > 1) {
              remark = record.remark ? `${record.remark} - ${i + 1}` : `${i + 1}`;
            }
            const endpoint: HostEndpoint = { dest: ip, port, remark, forceTls };
            const sni = record.overrideSniFromAddress ? ip : poolSni(record, shared);
            if (!record.keepSniBlank && sni) endpoint.sni = sni;
            if (record.alpn && record.alpn.length > 0) endpoint.alpn = record.alpn;
            if (record.allowInsecure) endpoint.allowInsecure = true;
            fillEndpoint(endpoint);
          }
          continue;
        }
      }
      const endpoint: HostEndpoint = { dest, port, remark: record.remark || '', forceTls };
      const sni = record.overrideSniFromAddress ? dest : poolSni(record, shared);
      if (!record.keepSniBlank && sni) endpoint.sni = sni;
      if (record.alpn && record.alpn.length > 0) endpoint.alpn = record.alpn;
      if (record.allowInsecure) endpoint.allowInsecure = true;
      fillEndpoint(endpoint);
    }
  }
  return endpoints;
}

// allHostsExcluded mirrors the backend's closed case: the inbound has enabled Hosts and every one
// is excluded from subType, so it renders nothing there instead of its own address.
export function allHostsExcluded(
  records: HostRecord[],
  inboundId: number,
  subType: 'raw' | 'clash' = 'raw',
): boolean {
  const enabled = records.filter((r) => !r.isDisabled && r.inboundIds.includes(inboundId));
  return enabled.length > 0 && enabled.every((r) => r.excludeFromSubTypes?.includes(subType));
}

// Panel-built links read Hosts for every protocol, mirroring the backend:
// the subscription and the client-links API apply Host records regardless of
// protocol, so the inbounds page previews do the same.
export function hostLinksClosed(inboundId: number, records: HostRecord[]): boolean {
  return allHostsExcluded(records, inboundId);
}

export function withHostEndpoints(
  inbound: Inbound,
  inboundId: number,
  records: HostRecord[],
  hostOverride: string,
  fallbackHostname: string,
  pools?: PoolHostContext,
): Inbound {
  const defaultDest = resolveAddr(inbound, hostOverride, fallbackHostname);
  const endpoints = hostEndpointsFor(records, inboundId, inbound.port, defaultDest, 'raw', pools);
  if (endpoints.length === 0) return inbound;
  const externalProxy: ExternalProxyEntry[] = endpoints.map((endpoint) => {
    const entry: ExternalProxyEntry = {
      forceTls: endpoint.forceTls,
      dest: endpoint.dest,
      port: endpoint.port,
      remark: endpoint.remark,
    };
    if (endpoint.sni) entry.sni = endpoint.sni;
    if (endpoint.alpn && endpoint.alpn.length > 0) {
      entry.alpn = endpoint.alpn as ExternalProxyEntry['alpn'];
    }
    if (endpoint.allowInsecure) entry.allowInsecure = true;
    if (endpoint.fingerprint) {
      entry.fingerprint = endpoint.fingerprint as ExternalProxyEntry['fingerprint'];
    }
    if (endpoint.cipherSuites) entry.cipherSuites = endpoint.cipherSuites;
    if (endpoint.pinnedPeerCertSha256 && endpoint.pinnedPeerCertSha256.length > 0) {
      entry.pinnedPeerCertSha256 = endpoint.pinnedPeerCertSha256;
    }
    if (endpoint.verifyPeerCertByName) {
      entry.verifyPeerCertByName = endpoint.verifyPeerCertByName;
    }
    if (endpoint.echConfigList) entry.echConfigList = endpoint.echConfigList;
    if (endpoint.vlessRoute) entry.vlessRoute = endpoint.vlessRoute;
    if (endpoint.hostHeader) entry.hostHeader = endpoint.hostHeader;
    if (endpoint.path) entry.path = endpoint.path;
    return entry;
  });
  return {
    ...inbound,
    streamSettings: { ...inbound.streamSettings, externalProxy },
  } as Inbound;
}
