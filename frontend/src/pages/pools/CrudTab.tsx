// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { PlusOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import type { Resource } from '@/api/pools';

export type Values = Record<string, unknown>;

export interface Option {
  value: string | number;
  label: string;
  // Secondary line under the label in the open list.
  desc?: string;
}

export interface FieldDef {
  name: string;
  label: string;
  tip: string;
  kind: 'text' | 'number' | 'switch' | 'select' | 'lines' | 'secret';
  options?: Option[];
  // A select that may stay empty: shows a clear button.
  optional?: boolean;
  // Several defs may share a name when their show conditions never overlap (per-type labels).
  show?: (v: Values) => boolean;
  required?: boolean;
  // Shown instead of the generic "please enter" text when a required field is empty.
  requiredMsg?: string;
  min?: number;
  max?: number;
  prefix?: string;
  // Common values offered as one-click tags under a number input.
  presets?: number[];
  placeholder?: string;
}

const DOCS_ROOT = 'https://github.com/maksimkurb/lucx-ui/blob/main/docs/content/docs';

// Page of the docs "pools" section that explains each tab.
export type DocPage = 'index' | 'tunnels' | 'lanes' | 'openwrt';

export function poolsDocsUrl(page: DocPage, language: string): string {
  return `${DOCS_ROOT}/${language.startsWith('ru') ? 'ru' : 'en'}/pools/${page}.mdx`;
}

// PoolsIntro is the info box on top of each tab: what it is, the setup order, and the guide link.
export function PoolsIntro({ text, doc }: { text: string; doc: DocPage }) {
  const { t, i18n } = useTranslation();
  return (
    <Alert
      type="info"
      showIcon
      style={{ marginBottom: 12 }}
      message={text}
      description={
        <>
          {t('pages.pools.order')}{' '}
          <Typography.Link href={poolsDocsUrl(doc, i18n.language)} target="_blank" rel="noreferrer">
            {t('pages.pools.docsLink')}
          </Typography.Link>
        </>
      }
    />
  );
}

interface Props<T extends { id: number }> {
  kind: string;
  intro: string;
  doc: DocPage;
  api: Resource<T>;
  fields: FieldDef[];
  columns: ColumnsType<T>;
  blank: Values;
  toForm: (row: T) => Values;
  fromForm: (v: Values) => Partial<T>;
  rowActions?: (row: T, reload: () => void) => ReactNode;
  extra?: ReactNode;
}

// Props that Form.Item injects into its only child; they must reach the antd control.
interface Injected {
  value?: unknown;
  checked?: boolean;
  onChange?: (arg: unknown) => void;
  id?: string;
}

// renderOption shows an option's label with its description as a secondary line.
export function renderOption(o: { data: Option }) {
  return (
    <div>
      <div>{o.data.label}</div>
      {o.data.desc && (
        <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'normal' }}>
          {o.data.desc}
        </Typography.Text>
      )}
    </div>
  );
}

function Control({ f, value, checked, onChange, id }: { f: FieldDef } & Injected) {
  switch (f.kind) {
    case 'number':
      return (
        <>
          <InputNumber
            id={id}
            style={{ width: '100%' }}
            aria-label={f.label}
            min={f.min}
            max={f.max}
            prefix={f.prefix}
            placeholder={f.placeholder}
            value={value as number | null | undefined}
            onChange={onChange}
          />
          {f.presets && (
            <Space size={4} style={{ marginTop: 4 }}>
              {f.presets.map((n) => (
                <Tag key={n} style={{ cursor: 'pointer' }} onClick={() => onChange?.(n)}>
                  {f.prefix}
                  {n}
                </Tag>
              ))}
            </Space>
          )}
        </>
      );
    case 'switch':
      return <Switch id={id} aria-label={f.label} checked={checked} onChange={onChange} />;
    case 'select':
      return (
        <Select
          id={id}
          aria-label={f.label}
          options={f.options}
          showSearch
          allowClear={f.optional}
          filterOption={(input, o) =>
            String(o?.label ?? '')
              .toLowerCase()
              .includes(input.toLowerCase())
          }
          optionLabelProp="label"
          optionRender={renderOption}
          value={value as string | number | undefined}
          onChange={onChange}
        />
      );
    case 'lines':
      return (
        <Input.TextArea
          id={id}
          rows={3}
          aria-label={f.label}
          placeholder={f.placeholder}
          value={value as string | undefined}
          onChange={onChange}
        />
      );
    case 'secret':
      return (
        <Input.Password
          id={id}
          autoComplete="new-password"
          aria-label={f.label}
          value={value as string | undefined}
          onChange={onChange}
        />
      );
    default:
      return (
        <Input
          id={id}
          aria-label={f.label}
          placeholder={f.placeholder}
          value={value as string | undefined}
          onChange={onChange}
        />
      );
  }
}

// CrudTab lists one resource and edits it in a modal built from its field definitions.
export default function CrudTab<T extends { id: number }>(props: Props<T>) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [form] = Form.useForm<Values>();
  const [editing, setEditing] = useState<T | null>(null);
  const [open, setOpen] = useState(false);
  const [msg, holder] = message.useMessage();
  const values = Form.useWatch([], form) ?? {};

  const { data } = useQuery({
    queryKey: keys.pools(props.kind),
    queryFn: () => props.api.list(),
    refetchInterval: 15000,
  });
  const rows = data?.success ? (data.obj ?? []) : [];
  const reload = () => void qc.invalidateQueries({ queryKey: ['pools'] });

  const save = useMutation({
    mutationFn: async (v: Values) => {
      const body = props.fromForm(v);
      const res = editing ? await props.api.update(editing.id, body) : await props.api.add(body);
      if (!res.success) throw new Error(res.msg);
    },
    onSuccess: () => {
      setOpen(false);
      reload();
    },
    onError: (e: Error) => void msg.error(e.message),
  });

  const remove = async (row: T) => {
    const res = await props.api.del(row.id);
    if (!res.success && res.msg) void msg.error(res.msg);
    reload();
  };

  const openModal = (row: T | null) => {
    setEditing(row);
    form.resetFields();
    form.setFieldsValue(row ? props.toForm(row) : props.blank);
    setOpen(true);
  };

  const columns: ColumnsType<T> = [
    ...props.columns,
    {
      key: 'actions',
      render: (_: unknown, row: T) => (
        <Space>
          <Button size="small" onClick={() => openModal(row)}>
            {t('edit')}
          </Button>
          {props.rowActions?.(row, reload)}
          <Popconfirm title={t('sure')} onConfirm={() => void remove(row)}>
            <Button size="small" danger>
              {t('delete')}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div>
      {holder}
      <PoolsIntro text={props.intro} doc={props.doc} />
      <Space style={{ marginBottom: 12 }}>
        <Button type="primary" icon={<PlusOutlined aria-hidden />} onClick={() => openModal(null)}>
          {t('add')}
        </Button>
        {props.extra}
      </Space>
      <Table<T> rowKey="id" size="small" dataSource={rows} columns={columns} pagination={false} />
      <Modal
        open={open}
        title={editing ? t('edit') : t('add')}
        onCancel={() => setOpen(false)}
        onOk={() => form.submit()}
        okText={t('save')}
        cancelText={t('cancel')}
        confirmLoading={save.isPending}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" onFinish={(v) => save.mutate(v)}>
          {props.fields.map((f, i) =>
            f.show && !f.show(values) ? null : (
              <Form.Item
                key={`${f.name}:${i}`}
                name={f.name}
                label={f.label}
                tooltip={f.tip}
                valuePropName={f.kind === 'switch' ? 'checked' : 'value'}
                rules={f.required ? [{ required: true, message: f.requiredMsg }] : undefined}
              >
                <Control f={f} />
              </Form.Item>
            ),
          )}
        </Form>
      </Modal>
    </div>
  );
}
