// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Collapse,
  Form,
  Input,
  InputNumber,
  Select,
  Space,
  Switch,
  Tooltip,
  Typography,
  message,
} from 'antd';
import { CopyOutlined, DownloadOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { poolsApi, type SprayRulesBundle, type SprayRulesRequest } from '@/api/pools';
import { parseSprayInterval } from '@/lib/spray-interval';

import { PoolsIntro, renderOption } from './CrudTab';
import { useLocalInboundOptions, usePickOptions, usePoolsText } from './tabs';

// uninstallOf turns the install one-liner into the one that removes the rules again.
export function uninstallOf(cmd: string): string {
  return cmd.endsWith('| sh') ? `${cmd} -s -- --uninstall` : '';
}

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

type FormValues = SprayRulesRequest & { overrideS4?: boolean; intervalText?: string };

// RulesTab renders the client firewall rules of one lane, with copy and download per file.
export default function RulesTab({ subId }: { subId?: string }) {
  const { t } = useTranslation();
  const p = usePoolsText();
  const [msg, holder] = message.useMessage();
  const [form] = Form.useForm<FormValues>();
  const [bundle, setBundle] = useState<SprayRulesBundle | null>(null);
  const [poolMode, setPoolMode] = useState<'off' | 'auto' | 'fixed'>('off');
  const [poolPrefixes, setPoolPrefixes] = useState('');
  const pickOptions = usePickOptions();
  const { data } = useQuery({
    queryKey: keys.pools('lanes'),
    queryFn: () => poolsApi.lanes.list(),
  });
  const lanes = (data?.success ? (data.obj ?? []) : []).filter((l) => l.lane !== 'hop');
  const inbounds = useLocalInboundOptions();
  // With a subscription the server picks the lane of its inbounds and builds the fetch URL itself.
  const bySub = Boolean(subId);

  const generate = async ({ overrideS4, intervalText, ...v }: FormValues) => {
    // The form rule has already refused text that is not an interval.
    const interval = parseSprayInterval(intervalText ?? '') ?? { min: 0, max: 0 };
    const res = await poolsApi.rules({
      ...v,
      intervalSec: interval.min || 30,
      intervalMaxSec: interval.max,
      clientListen: Number(v.clientListen ?? 0),
      // Empty override: the server takes S4 from the AWG inbound of the lane.
      s4: overrideS4 ? Number(v.s4 ?? 0) : 0,
      wanDev: v.wanDev ?? '',
      fetchUrl: bySub ? '' : (v.fetchUrl ?? ''),
      subId: subId ?? '',
    });
    if (!res.success || !res.obj) {
      void msg.error(res.msg);
      return;
    }
    setBundle(res.obj);
  };

  const copy = (text: string) =>
    void navigator.clipboard.writeText(text).then(() => void msg.success(t('copied')));

  const poolArg =
    poolMode === 'auto'
      ? '--client-pool auto'
      : poolMode === 'fixed' && poolPrefixes.trim()
        ? `--client-pool '${poolPrefixes.trim().replace(/'/g, '')}'`
        : '';

  const files = bundle
    ? [{ path: 'spray.nft', content: bundle.nft, exec: false }, ...bundle.files]
    : [];
  if (bundle?.fallback)
    files.push({
      path: 'spray.fallback.nft',
      content: bundle.fallback,
      exec: false,
    });

  return (
    <div>
      {holder}
      <PoolsIntro text={p('intro.rules')} doc="openwrt" />
      <Form<FormValues>
        form={form}
        layout="vertical"
        initialValues={{
          format: 'openwrt',
          v6: true,
          pick: 'packet',
          intervalText: '30',
          s4: 0,
          overrideS4: false,
        }}
        onFinish={(v) => void generate(v)}
      >
        <Form.Item
          name="laneId"
          label={p('f.laneRef')}
          tooltip={p('tip.laneRules')}
          rules={[{ required: !bySub, message: p('req.laneRules') }]}
        >
          <Select
            allowClear={bySub}
            options={lanes.map((l) => ({
              value: l.id,
              label: `${inbounds.find((o) => o.value === l.inboundId)?.label ?? `#${l.inboundId}`} - ${l.lane}`,
            }))}
          />
        </Form.Item>
        <Form.Item name="format" label={p('f.format')} tooltip={p('tip.format')}>
          <Select
            options={[
              { value: 'openwrt', label: 'OpenWrt (fw4)' },
              { value: 'nft', label: 'nftables' },
              { value: 'iptables', label: 'iptables' },
            ]}
          />
        </Form.Item>
        <Form.Item name="pick" label={p('f.pick')} tooltip={p('tip.pick')}>
          <Select options={pickOptions} optionLabelProp="label" optionRender={renderOption} />
        </Form.Item>
        <Form.Item name="v6" label={p('f.v6')} tooltip={p('tip.v6')} valuePropName="checked">
          <Switch />
        </Form.Item>
        <Form.Item
          name="intervalText"
          label={p('f.interval')}
          tooltip={p('tip.interval')}
          rules={[
            {
              validator: (_, value?: string) =>
                parseSprayInterval(value ?? '')
                  ? Promise.resolve()
                  : Promise.reject(new Error(t('pages.xray.awgOutbound.sprayIntervalInvalid'))),
            },
          ]}
        >
          <Input placeholder="30 / 40-90" />
        </Form.Item>
        <Collapse
          ghost
          style={{ marginBottom: 12 }}
          items={[
            {
              key: 'advanced',
              label: p('advanced'),
              forceRender: true,
              children: (
                <>
                  <Form.Item name="wanDev" label={p('f.wan')} tooltip={p('tip.wan')}>
                    <Input placeholder="wan" />
                  </Form.Item>
                  <Form.Item
                    name="clientListen"
                    label={p('f.clientListen')}
                    tooltip={p('tip.clientListen')}
                  >
                    <InputNumber min={0} max={65535} style={{ width: '100%' }} />
                  </Form.Item>
                  <Form.Item
                    name="overrideS4"
                    label={p('f.overrideS4')}
                    tooltip={p('tip.overrideS4')}
                    valuePropName="checked"
                  >
                    <Switch />
                  </Form.Item>
                  <Form.Item noStyle shouldUpdate={(a, b) => a.overrideS4 !== b.overrideS4}>
                    {({ getFieldValue }) =>
                      getFieldValue('overrideS4') ? (
                        <Form.Item name="s4" label={p('f.s4')} tooltip={p('tip.s4')}>
                          <InputNumber min={0} style={{ width: '100%' }} />
                        </Form.Item>
                      ) : null
                    }
                  </Form.Item>
                </>
              ),
            },
          ]}
        />
        {!bySub && (
          <Form.Item name="fetchUrl" label={p('f.fetchUrl')} tooltip={p('tip.fetchUrl')}>
            <Input placeholder="https://panel.example.com/sub/<subId>/spray.nft" />
          </Form.Item>
        )}
        <Form.Item
          name="poolMode"
          label={p('f.clientPoolMode')}
          tooltip={p('tip.clientPoolMode')}
          initialValue="off"
        >
          <Select
            value={poolMode}
            onChange={(v) => setPoolMode(v as 'off' | 'auto' | 'fixed')}
            options={[
              { value: 'off', label: p('clientPool.off') },
              { value: 'auto', label: p('clientPool.auto') },
              { value: 'fixed', label: p('clientPool.fixed') },
            ]}
          />
        </Form.Item>
        {poolMode === 'fixed' && (
          <div style={{ marginBottom: 16 }}>
            <Tooltip title={p('tip.clientPool')}>
              <Typography.Text strong>{p('f.clientPoolPrefixes')}</Typography.Text>
            </Tooltip>
            <Input
              value={poolPrefixes}
              onChange={(e) => setPoolPrefixes(e.target.value)}
              placeholder="2001:db8:aa::/56"
              aria-label={p('f.clientPoolPrefixes')}
            />
          </div>
        )}
        <Button type="primary" htmlType="submit">
          {p('generate')}
        </Button>
      </Form>
      {bundle && (
        <div style={{ marginTop: 16 }}>
          {bundle.install && (
            <div style={{ marginBottom: 16 }}>
              <Typography.Title level={5}>{p('installTitle')}</Typography.Title>
              <Typography.Paragraph type="secondary">{p('installHint')}</Typography.Paragraph>
              {[
                {
                  key: 'curl',
                  label: p('installCurl'),
                  cmd: poolArg ? `${bundle.install} -s -- ${poolArg}` : bundle.install,
                },
                {
                  key: 'wget',
                  label: p('installWget'),
                  cmd: poolArg
                    ? `${bundle.installWget ?? ''} -s -- ${poolArg}`
                    : (bundle.installWget ?? ''),
                },
                {
                  key: 'uninstall',
                  label: p('installUninstall'),
                  cmd: uninstallOf(bundle.install),
                },
                {
                  key: 'diag',
                  label: p('installDiag'),
                  cmd: bundle.install.endsWith('| sh') ? `${bundle.install} -s -- --diag` : '',
                },
              ]
                .filter((c) => c.cmd)
                .map((c) => (
                  <div key={c.key} style={{ marginBottom: 8 }}>
                    <Typography.Text type="secondary">{c.label}</Typography.Text>
                    <Space.Compact style={{ width: '100%' }}>
                      <Input readOnly value={c.cmd} aria-label={c.label} />
                      <Button
                        icon={<CopyOutlined aria-hidden />}
                        aria-label={`${t('copy')}: ${c.label}`}
                        onClick={() => copy(c.cmd)}
                      >
                        {t('copy')}
                      </Button>
                    </Space.Compact>
                  </div>
                ))}
              <Typography.Title level={5}>{p('filesTitle')}</Typography.Title>
            </div>
          )}
          {bundle.notes.map((n) => (
            <Alert key={n} type="warning" showIcon style={{ marginBottom: 8 }} message={n} />
          ))}
          <Collapse
            defaultActiveKey={['spray.nft']}
            items={files.map((f) => ({
              key: f.path,
              label: f.path,
              extra: (
                <Space onClick={(e) => e.stopPropagation()}>
                  <Button
                    size="small"
                    icon={<CopyOutlined aria-hidden />}
                    onClick={() => copy(f.content)}
                  >
                    {t('copy')}
                  </Button>
                  <Button
                    size="small"
                    icon={<DownloadOutlined aria-hidden />}
                    onClick={() => download(f.path.split('/').pop() ?? 'file', f.content)}
                  >
                    {t('download')}
                  </Button>
                </Space>
              ),
              children: <pre style={{ overflow: 'auto', maxHeight: 360 }}>{f.content}</pre>,
            }))}
          />
        </div>
      )}
    </div>
  );
}
