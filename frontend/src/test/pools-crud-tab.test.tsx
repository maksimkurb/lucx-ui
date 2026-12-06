// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import type { Resource } from '@/api/pools';
import CrudTab, { type FieldDef } from '@/pages/pools/CrudTab';

import { renderWithProviders } from './test-utils';

interface Row {
  id: number;
  name: string;
  enable: boolean;
}

const fields: FieldDef[] = [
  { name: 'name', label: 'Row name', tip: 'tip', kind: 'text', required: true },
  { name: 'enable', label: 'Row enable', tip: 'tip', kind: 'switch' },
];

function setup(rows: Row[] = []) {
  const ok = { success: true, msg: '', obj: {} } as never;
  const api: Resource<Row> = {
    list: vi.fn().mockResolvedValue({ success: true, msg: '', obj: rows }),
    add: vi.fn().mockResolvedValue(ok),
    update: vi.fn().mockResolvedValue(ok),
    del: vi.fn().mockResolvedValue(ok),
  };
  const fromForm = vi.fn((v: Record<string, unknown>) => ({
    name: String(v.name ?? ''),
    enable: Boolean(v.enable),
  }));
  renderWithProviders(
    <CrudTab<Row>
      kind="test"
      intro="intro"
      doc="index"
      api={api}
      fields={fields}
      columns={[{ title: 'Name', dataIndex: 'name' }]}
      blank={{ enable: false }}
      toForm={(r) => ({ ...r })}
      fromForm={fromForm}
    />,
  );
  return { api, fromForm };
}

afterEach(() => vi.restoreAllMocks());

describe('CrudTab form controls', () => {
  it('delivers typed and toggled values to fromForm and api.add', async () => {
    const { api, fromForm } = setup();
    fireEvent.click(await screen.findByText('Add'));
    fireEvent.change(await screen.findByLabelText('Row name'), { target: { value: 'broker-1' } });
    fireEvent.click(screen.getByLabelText('Row enable'));
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(api.add).toHaveBeenCalled());
    expect(fromForm).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'broker-1', enable: true }),
    );
    expect(api.add).toHaveBeenCalledWith({ name: 'broker-1', enable: true });
  });

  it('shows the stored values when a row is edited', async () => {
    setup([{ id: 3, name: 'stored-name', enable: true }]);
    fireEvent.click(await screen.findByText('Edit'));
    const input = (await screen.findByLabelText('Row name')) as HTMLInputElement;
    expect(input.value).toBe('stored-name');
    expect(screen.getByLabelText('Row enable').getAttribute('aria-checked')).toBe('true');
  });
});
