// The path interval of a lane: "54" (fixed) or "40-90" (a range), in seconds.
export interface SprayInterval {
  min: number;
  max: number;
}

const MIN_SECONDS = 5;
const MAX_SECONDS = 86400;

export function formatSprayInterval(min: number, max: number): string {
  if (!min) return '';
  return max > min ? `${min}-${max}` : String(min);
}

// Returns null for text that is not an interval; an empty text is the default (0, 0).
export function parseSprayInterval(text: string): SprayInterval | null {
  const t = text.trim();
  if (t === '') return { min: 0, max: 0 };
  const m = /^(\d+)(?:\s*-\s*(\d+))?$/.exec(t);
  if (!m) return null;
  const min = Number(m[1]);
  const max = m[2] === undefined ? 0 : Number(m[2]);
  if (min < MIN_SECONDS || min > MAX_SECONDS || max > MAX_SECONDS) return null;
  if (m[2] !== undefined && max < min) return null;
  return { min, max: max > min ? max : 0 };
}
