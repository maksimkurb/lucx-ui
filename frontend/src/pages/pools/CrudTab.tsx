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
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { PlusOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import type { Resource } from '@/api/pools';

export type Values = Record<string, unknown>;

export interface FieldDef {
  name: string;
  label: string;
  tip?: string;
  kind: 'text' | 'number' | 'switch' | 'select' | 'lines' | 'secret';
  options?: { value: string | number; label: string }[];
  show?: (v: Values) => boolean;
  required?: boolean;
}

interface Props<T extends { id: number }> {
  kind: string;
  intro: string;
  api: Resource<T>;
  fields: FieldDef[];
  columns: ColumnsType<T>;
  blank: Values;
  toForm: (row: T) => Values;
  fromForm: (v: Values) => Partial<T>;
  rowActions?: (row: T, reload: () => void) => ReactNode;
  extra?: ReactNode;
}

function Control({ f }: { f: FieldDef }) {
  switch (f.kind) {
    case 'number':
      return <InputNumber style={{ width: '100%' }} aria-label={f.label} />;
    case 'switch':
      return <Switch aria-label={f.label} />;
    case 'select':
      return <Select options={f.options} aria-label={f.label} />;
    case 'lines':
      return <Input.TextArea rows={3} aria-label={f.label} />;
    case 'secret':
      return <Input.Password autoComplete="new-password" aria-label={f.label} />;
    default:
      return <Input aria-label={f.label} />;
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
      <Alert type="info" showIcon style={{ marginBottom: 12 }} message={props.intro} />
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
          {props.fields
            .filter((f) => !f.show || f.show(values))
            .map((f) => (
              <Form.Item
                key={f.name}
                name={f.name}
                label={f.label}
                tooltip={f.tip}
                valuePropName={f.kind === 'switch' ? 'checked' : 'value'}
                rules={f.required ? [{ required: true }] : undefined}
              >
                <Control f={f} />
              </Form.Item>
            ))}
        </Form>
      </Modal>
    </div>
  );
}
