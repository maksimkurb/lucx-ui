// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { FormProvider } from 'react-hook-form';
import { Button, Card, Form, Input, InputNumber, Modal, Switch, Table, Tag, message } from 'antd';
import { CheckCircleFilled, CloseCircleFilled, SettingOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';

import { masqueHealthApi } from '@/api/masque-health';
import { keys } from '@/api/queryKeys';
import { FormField, rhfZodValidate, useZodForm } from '@/components/form/rhf';
import {
  MasqueHealthSettingsSchema,
  type MasqueHealthSettings,
  type MasqueHealthState,
  type MasqueHealthStatus,
  type MasqueProbeResult,
} from '@/schemas/masque-health';
import { IntlUtil } from '@/utils';

const STATE_COLOR: Record<MasqueHealthState, string> = {
  unknown: 'default',
  ok: 'green',
  degraded: 'orange',
  network_down: 'red',
  recovering: 'blue',
  limited: 'red',
};

function useStateLabels(): Record<MasqueHealthState, string> {
  const { t } = useTranslation();
  return {
    unknown: t('pages.xray.masqueHealth.stateUnknown'),
    ok: t('pages.xray.masqueHealth.stateOk'),
    degraded: t('pages.xray.masqueHealth.stateDegraded'),
    network_down: t('pages.xray.masqueHealth.stateNetworkDown'),
    recovering: t('pages.xray.masqueHealth.stateRecovering'),
    limited: t('pages.xray.masqueHealth.stateLimited'),
  };
}

function ProbeCell({ result, never }: { result: MasqueProbeResult; never: boolean }) {
  const { t } = useTranslation();
  if (never) return <span>—</span>;
  return result.ok ? (
    <span>
      <CheckCircleFilled aria-hidden style={{ color: 'var(--ant-color-success)' }} />{' '}
      {t('pages.xray.masqueHealth.latencyMs', { ms: result.latencyMs })}
    </span>
  ) : (
    <span title={result.error}>
      <CloseCircleFilled aria-hidden style={{ color: 'var(--ant-color-error)' }} />{' '}
      {result.error || t('pages.xray.masqueHealth.stateNetworkDown')}
    </span>
  );
}

function SettingsModal({
  open,
  settings,
  onClose,
}: {
  open: boolean;
  settings: MasqueHealthSettings;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [messageApi, holder] = message.useMessage();
  const form = useZodForm(MasqueHealthSettingsSchema, { defaultValues: settings });
  useEffect(() => {
    if (open) form.reset(settings);
  }, [open, settings, form]);

  const onSave = form.handleSubmit(async (values) => {
    const res = await masqueHealthApi.save(values);
    if (!res.success) {
      if (res.msg) messageApi.error(res.msg);
      return;
    }
    await queryClient.invalidateQueries({ queryKey: keys.masqueHealth() });
    onClose();
  });

  const v = (field: keyof MasqueHealthSettings) =>
    rhfZodValidate(MasqueHealthSettingsSchema.shape[field]);

  return (
    <Modal
      open={open}
      title={t('pages.xray.masqueHealth.settingsButton')}
      okText={t('save')}
      cancelText={t('cancel')}
      onCancel={onClose}
      onOk={() => void onSave()}
      confirmLoading={form.formState.isSubmitting}
      destroyOnHidden
    >
      {holder}
      <FormProvider {...form}>
        <Form layout="vertical">
          <FormField
            name="enabled"
            control={form.control}
            label={t('pages.xray.masqueHealth.enabled')}
          >
            <Switch />
          </FormField>
          <FormField
            name="intervalSec"
            control={form.control}
            label={t('pages.xray.masqueHealth.interval')}
            rules={{ validate: v('intervalSec') }}
          >
            <InputNumber min={10} max={3600} style={{ width: '100%' }} />
          </FormField>
          <FormField
            name="failThreshold"
            control={form.control}
            label={t('pages.xray.masqueHealth.threshold')}
            rules={{ validate: v('failThreshold') }}
          >
            <InputNumber min={1} max={20} style={{ width: '100%' }} />
          </FormField>
          <FormField
            name="maxReconnectsPerHour"
            control={form.control}
            label={t('pages.xray.masqueHealth.maxReconnects')}
            rules={{ validate: v('maxReconnectsPerHour') }}
          >
            <InputNumber min={1} max={60} style={{ width: '100%' }} />
          </FormField>
          <FormField
            name="probeUrl"
            control={form.control}
            label={t('pages.xray.masqueHealth.probeUrl')}
            rules={{ validate: v('probeUrl') }}
          >
            <Input />
          </FormField>
          <FormField
            name="cloudflareUrl"
            control={form.control}
            label={t('pages.xray.masqueHealth.cloudflareUrl')}
            rules={{ validate: v('cloudflareUrl') }}
          >
            <Input />
          </FormField>
        </Form>
      </FormProvider>
    </Modal>
  );
}

// Status of the MASQUE (WARP) outbounds' health check, shown above the outbound list.
export default function MasqueHealthCard() {
  const { t } = useTranslation();
  const labels = useStateLabels();
  const [settingsOpen, setSettingsOpen] = useState(false);
  const { data } = useQuery({
    queryKey: keys.masqueHealth(),
    queryFn: () => masqueHealthApi.get(),
    refetchInterval: 15000,
  });
  const view = data?.success ? (data.obj ?? undefined) : undefined;
  if (!view) return null;

  const when = (ms: number) =>
    ms > 0 ? IntlUtil.formatDate(ms) : t('pages.xray.masqueHealth.never');

  const columns: ColumnsType<MasqueHealthStatus> = [
    { title: t('pages.xray.outbound.tag'), dataIndex: 'tag', key: 'tag' },
    {
      title: t('pages.xray.masqueHealth.colState'),
      key: 'state',
      render: (_v, r) => (
        <>
          <Tag color={STATE_COLOR[r.state]}>{labels[r.state]}</Tag>
          {r.consecutiveFailures > 0 && (
            <span>
              {t('pages.xray.masqueHealth.failedCycles', { count: r.consecutiveFailures })}
            </span>
          )}
        </>
      ),
    },
    {
      title: t('pages.xray.masqueHealth.colLastProbe'),
      key: 'last',
      render: (_v, r) => when(r.lastProbeAt),
    },
    {
      title: t('pages.xray.masqueHealth.colNonCloudflare'),
      key: 'nonCf',
      render: (_v, r) => <ProbeCell result={r.probe.nonCloudflare} never={r.lastProbeAt === 0} />,
    },
    {
      title: t('pages.xray.masqueHealth.colCloudflare'),
      key: 'cf',
      render: (_v, r) => <ProbeCell result={r.probe.cloudflare} never={r.lastProbeAt === 0} />,
    },
    {
      title: t('pages.xray.masqueHealth.colReconnects'),
      key: 'reconnects',
      render: (_v, r) => (
        <span title={t('pages.xray.masqueHealth.lastReconnect', { time: when(r.lastReconnectAt) })}>
          {r.reconnects}
        </span>
      ),
    },
  ];

  return (
    <Card
      size="small"
      style={{ marginBottom: 12 }}
      title={t('pages.xray.masqueHealth.title')}
      extra={
        <Button
          size="small"
          icon={<SettingOutlined aria-hidden />}
          onClick={() => setSettingsOpen(true)}
        >
          {t('pages.xray.masqueHealth.settingsButton')}
        </Button>
      }
    >
      <div style={{ marginBottom: 8, color: 'var(--ant-color-text-secondary)', fontSize: 12 }}>
        {t('pages.xray.masqueHealth.balancerHint')}
      </div>
      {view.settings.enabled ? (
        <Table
          columns={columns}
          dataSource={view.outbounds}
          rowKey="tag"
          pagination={false}
          size="small"
          scroll={{ x: 'max-content' }}
        />
      ) : (
        <span>{t('pages.xray.masqueHealth.disabled')}</span>
      )}
      <SettingsModal
        open={settingsOpen}
        settings={view.settings}
        onClose={() => setSettingsOpen(false)}
      />
    </Card>
  );
}
