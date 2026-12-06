// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import type { ComponentProps } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { render, fireEvent, waitFor, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { ThemeProvider } from '@/hooks/useTheme';
import ClientFormModal from '@/pages/clients/ClientFormModal';
import type { ClientRecord, InboundOption } from '@/hooks/useClients';

const AWG_INBOUND = {
  id: 7,
  port: 51820,
  protocol: 'awg',
  tag: 'awg-in',
  enable: true,
  awgVersion: '2',
} as unknown as InboundOption;

const CLIENT = {
  email: 'peer@x',
  subId: 'subpeer',
  enable: true,
  publicKey: 'pub',
  privateKey: 'priv',
  allowedIPs: '10.8.0.2/32',
  forwardedPorts: '',
  listenPort: 51234,
} as unknown as ClientRecord;

function open(save: ComponentProps<typeof ClientFormModal>['save']) {
  render(
    <ThemeProvider>
      <QueryClientProvider
        client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}
      >
        <ClientFormModal
          open
          mode="edit"
          client={CLIENT}
          inbounds={[AWG_INBOUND]}
          attachedIds={[7]}
          save={save}
          onOpenChange={() => {}}
        />
      </QueryClientProvider>
    </ThemeProvider>,
  );
}

describe('ClientFormModal — AWG listen port', () => {
  it('shows the stored port and sends an edited one', async () => {
    const save = vi.fn().mockResolvedValue({ success: true });
    open(save);
    fireEvent.click(await screen.findByRole('tab', { name: 'Credentials' }));
    const input = (await screen.findByLabelText('Listen port')) as HTMLInputElement;
    expect(input.value).toBe('51234');
    fireEvent.change(input, { target: { value: '52000' } });
    fireEvent.click(screen.getByRole('button', { name: /save/i }));
    await waitFor(() => expect(save).toHaveBeenCalled());
    expect((save.mock.calls[0][0] as Record<string, unknown>).listenPort).toBe(52000);
  });
});
