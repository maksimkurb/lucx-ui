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
  message,
} from 'antd';
import { CopyOutlined, DownloadOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { poolsApi, type SprayRulesBundle, type SprayRulesRequest } from '@/api/pools';

import { PoolsIntro, renderOption } from './CrudTab';
import { useLocalInboundOptions, usePickOptions, usePoolsText } from './tabs';

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

// RulesTab renders the client firewall rules of one lane, with copy and download per file.
export default function RulesTab({ subId }: { subId?: string }) {
  const { t } = useTranslation();
  const p = usePoolsText();
  const [msg, holder] = message.useMessage();
  const [form] = Form.useForm<SprayRulesRequest>();
  const [bundle, setBundle] = useState<SprayRulesBundle | null>(null);
  const pickOptions = usePickOptions();
  const { data } = useQuery({
    queryKey: keys.pools('lanes'),
    queryFn: () => poolsApi.lanes.list(),
  });
  const lanes = (data?.success ? (data.obj ?? []) : []).filter((l) => l.lane !== 'hop');
  const inbounds = useLocalInboundOptions();
  // With a subscription the server picks the lane of its inbounds and builds the fetch URL itself.
  const bySub = Boolean(subId);

  const generate = async (v: SprayRulesRequest) => {
    const res = await poolsApi.rules({
      ...v,
      intervalSec: Number(v.intervalSec ?? 30),
      clientListen: Number(v.clientListen ?? 0),
      s4: Number(v.s4 ?? 0),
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
      <Form<SprayRulesRequest>
        form={form}
        layout="vertical"
        initialValues={{
          format: 'openwrt',
          v6: true,
          pick: 'packet',
          intervalSec: 30,
          s4: 0,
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
        <Form.Item name="intervalSec" label={p('f.interval')} tooltip={p('tip.interval')}>
          <InputNumber min={5} style={{ width: '100%' }} />
        </Form.Item>
        <Form.Item name="wanDev" label={p('f.wan')} tooltip={p('tip.wan')}>
          <Input placeholder="wan" />
        </Form.Item>
        <Form.Item name="clientListen" label={p('f.clientListen')} tooltip={p('tip.clientListen')}>
          <InputNumber min={0} max={65535} style={{ width: '100%' }} />
        </Form.Item>
        <Form.Item name="s4" label={p('f.s4')} tooltip={p('tip.s4')}>
          <InputNumber min={0} style={{ width: '100%' }} />
        </Form.Item>
        {!bySub && (
          <Form.Item name="fetchUrl" label={p('f.fetchUrl')} tooltip={p('tip.fetchUrl')}>
            <Input placeholder="https://panel.example.com/sub/<subId>/spray.nft" />
          </Form.Item>
        )}
        <Button type="primary" htmlType="submit">
          {p('generate')}
        </Button>
      </Form>
      {bundle && (
        <div style={{ marginTop: 16 }}>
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
