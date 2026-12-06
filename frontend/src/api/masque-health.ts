// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { HttpUtil, Msg } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';
import {
  MasqueHealthViewSchema,
  type MasqueHealthSettings,
  type MasqueHealthView,
} from '@/schemas/masque-health';

const JSON_HEADERS = { headers: { 'Content-Type': 'application/json' } };
const BASE = '/panel/api/xray/masqueHealth';

export const masqueHealthApi = {
  get: async (): Promise<Msg<MasqueHealthView>> => {
    const raw = await HttpUtil.get<MasqueHealthView>(BASE, undefined, { silent: true });
    return parseMsg(raw, MasqueHealthViewSchema, 'xray/masqueHealth');
  },
  save: async (settings: MasqueHealthSettings): Promise<Msg<MasqueHealthView>> => {
    const raw = await HttpUtil.post<MasqueHealthView>(`${BASE}/settings`, settings, JSON_HEADERS);
    return parseMsg(raw, MasqueHealthViewSchema, 'xray/masqueHealth/settings');
  },
};
