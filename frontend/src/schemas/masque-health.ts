// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { z } from 'zod';
import {
  MasqueHealthSettingsSchema as GeneratedSettingsSchema,
  MasqueHealthStatusSchema as GeneratedStatusSchema,
  MasqueHealthViewSchema as GeneratedViewSchema,
  MasqueProbeResultSchema as GeneratedProbeResultSchema,
  type MasqueHealthSettings as GeneratedSettings,
  type MasqueHealthStatus as GeneratedStatus,
  type MasqueHealthView as GeneratedView,
  type MasqueProbeResult as GeneratedProbeResult,
} from '@/generated/zod';

export const MasqueHealthSettingsSchema = GeneratedSettingsSchema;
export type MasqueHealthSettings = GeneratedSettings;

export const MasqueProbeResultSchema = GeneratedProbeResultSchema;
export type MasqueProbeResult = GeneratedProbeResult;

export const MasqueHealthStateSchema = GeneratedStatusSchema.shape.state;
export type MasqueHealthState = z.infer<typeof MasqueHealthStateSchema>;

export const MasqueHealthStatusSchema = GeneratedStatusSchema;
export type MasqueHealthStatus = GeneratedStatus;

export const MasqueHealthViewSchema = GeneratedViewSchema;
export type MasqueHealthView = GeneratedView;
