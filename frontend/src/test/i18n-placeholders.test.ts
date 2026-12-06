import { readFileSync, readdirSync } from 'node:fs';
import { join, resolve } from 'node:path';

import { describe, expect, it } from 'vitest';

import { INTERPOLATION } from '@/i18n/react';

// The panel interpolates single-brace {name}; a {{name}} placeholder renders literally.
// Upper-case {{TOKEN}} strings document remark/subscription template tokens and stay.
const translationDir = join(resolve(process.cwd(), '..'), 'internal', 'web', 'translation');

function strings(obj: unknown, prefix = ''): [string, string][] {
  if (typeof obj === 'string') return [[prefix, obj]];
  if (obj === null || typeof obj !== 'object') return [];
  return Object.entries(obj).flatMap(([k, v]) => strings(v, prefix ? `${prefix}.${k}` : k));
}

describe('translation placeholders', () => {
  it('uses the single-brace interpolation syntax', () => {
    expect(INTERPOLATION.prefix).toBe('{');
    expect(INTERPOLATION.suffix).toBe('}');
  });

  it('has no double-brace i18n parameters in any locale', () => {
    const bad: string[] = [];
    for (const file of readdirSync(translationDir).filter((f) => f.endsWith('.json'))) {
      const data: unknown = JSON.parse(readFileSync(join(translationDir, file), 'utf8'));
      for (const [key, value] of strings(data)) {
        if (/\{\{[a-z]\w*\}\}/.test(value)) bad.push(`${file}: ${key}`);
      }
    }
    expect(bad).toEqual([]);
  });
});
