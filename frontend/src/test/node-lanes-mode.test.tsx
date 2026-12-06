import { fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import NodeFormModal from '@/pages/nodes/NodeFormModal';
import type { NodeRecord } from '@/api/queries/useNodesQuery';
import { renderWithProviders } from './test-utils';

vi.mock('@/api/queries/useOutboundTags', () => ({
  useOutboundTagGroups: () => ({ data: { outbounds: [], balancers: [] } }),
}));

const node = {
  id: 5,
  name: 'alpha',
  remark: '',
  scheme: 'https',
  address: 'alpha.example.com',
  port: 2053,
  basePath: '/',
  enable: true,
  allowPrivateAddress: false,
  tlsVerifyMode: 'verify',
  inboundSyncMode: 'selected',
  inboundTags: ['in-1'],
  hasApiToken: true,
} as unknown as NodeRecord;

function renderEdit(save: (p: Partial<NodeRecord>) => Promise<unknown>) {
  renderWithProviders(
    <NodeFormModal
      open
      mode="edit"
      node={node}
      testConnection={vi
        .fn()
        .mockResolvedValue({ success: true, obj: { status: 'online', latencyMs: 5 } })}
      fetchFingerprint={vi.fn()}
      fetchInbounds={vi.fn()}
      save={save as never}
      onOpenChange={() => {}}
    />,
  );
}

describe('node form: lanes-only mode', () => {
  it('offers the mode and saves it with no inbound tags', async () => {
    const save = vi.fn().mockResolvedValue({ success: true });
    renderEdit(save);
    fireEvent.mouseDown(await screen.findByLabelText('Inbound import'));
    fireEvent.click(
      await screen.findByText("Lanes and status only (leave the node's inbounds alone)"),
    );
    fireEvent.click(screen.getByText('Save'));
    await waitFor(() => expect(save).toHaveBeenCalled());
    expect(save.mock.calls[0][0]).toMatchObject({ inboundSyncMode: 'lanes', inboundTags: [] });
  });
});
