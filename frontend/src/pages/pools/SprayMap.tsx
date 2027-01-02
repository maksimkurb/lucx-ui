// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { theme } from 'antd';

import type { LanePacket } from '@/generated/types';

const SIDE = 16;
const FLIGHT_SEC = 0.9;
const NARROW = 560;
const MAX_FLYING = 400;

export interface SprayMapProps {
  packets: LanePacket[];
  // Rows on the client side, in a fixed order; packets of other peers use the nearest row.
  peers: string[];
  showRequests: boolean;
  showReplies: boolean;
  paused: boolean;
  // The cell requests are held on; undefined when every packet goes elsewhere.
  heldCell?: number;
  label: string;
  peersLabel: string;
  poolLabel: string;
  cellInfo: (requests: number, replies: number, held: boolean) => string[];
}

interface Flying {
  reply: boolean;
  peer: number;
  cell: number;
  // Seconds of flight, negative while the packet waits for its turn.
  t: number;
}

interface Cell {
  addr: string;
  requests: number;
  replies: number;
  reqHeat: number;
  repHeat: number;
}

interface Box {
  width: number;
  height: number;
  cell: number;
  x: number;
  y: number;
  narrow: boolean;
}

function layout(width: number): Box {
  if (width < NARROW) {
    const cell = Math.max(8, Math.floor((width - 4) / SIDE));
    return {
      width,
      height: 126 + cell * SIDE,
      cell,
      x: (width - cell * SIDE) / 2,
      y: 118,
      narrow: true,
    };
  }
  const height = Math.min(430, Math.max(330, width * 0.45));
  const cell = Math.floor((height - 34) / SIDE);
  return { width, height, cell, x: width - cell * SIDE - 4, y: 26, narrow: false };
}

const newCells = (): Cell[] =>
  Array.from({ length: SIDE * SIDE }, () => ({
    addr: '',
    requests: 0,
    replies: 0,
    reqHeat: 0,
    repHeat: 0,
  }));

// SprayMap draws sampled packets: client addresses on one side, the parts of the pool on the other.
export default function SprayMap(props: SprayMapProps) {
  const { token } = theme.useToken();
  const canvas = useRef<HTMLCanvasElement>(null);
  const flying = useRef<Flying[]>([]);
  const cells = useRef<Cell[]>(newCells());
  const latest = useRef({ props, token });
  const box = useRef<Box>(layout(NARROW));
  const [tip, setTip] = useState<{ lines: string[]; place: React.CSSProperties } | null>(null);

  useLayoutEffect(() => {
    latest.current = { props, token };
  });

  useEffect(() => {
    const { packets, peers } = latest.current.props;
    const first = packets[0]?.at ?? 0;
    for (const p of packets) {
      const row = peers.indexOf(p.peer);
      const at = row >= 0 ? row : p.peerPort % Math.max(1, peers.length);
      const c = cells.current[p.cell];
      if (!c) continue;
      c.addr = p.server;
      if (p.reply) c.replies += 1;
      else c.requests += 1;
      flying.current.push({
        reply: p.reply,
        peer: at,
        cell: p.cell,
        t: -Math.min(1000, p.at - first) / 1000,
      });
    }
    flying.current.splice(0, Math.max(0, flying.current.length - MAX_FLYING));
  }, [props.packets]);

  useEffect(() => {
    const el = canvas.current;
    const ctx = el?.getContext('2d');
    if (!el || !ctx) return undefined;
    const calm = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    const resize = () => {
      const width = el.clientWidth || NARROW;
      box.current = layout(width);
      const ratio = window.devicePixelRatio || 1;
      el.style.height = `${box.current.height}px`;
      el.width = Math.round(width * ratio);
      el.height = Math.round(box.current.height * ratio);
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
    };
    resize();
    const observer = new ResizeObserver(() => {
      if (el.clientWidth && el.clientWidth !== box.current.width) resize();
    });
    observer.observe(el);

    const step = (dt: number) => {
      for (const f of flying.current) {
        const before = f.t;
        f.t += dt;
        const c = cells.current[f.cell];
        if (f.reply && before <= 0 && f.t > 0) c.repHeat = 1;
        if (!f.reply && f.t >= FLIGHT_SEC) c.reqHeat = 1;
      }
      flying.current = flying.current.filter((f) => f.t < FLIGHT_SEC);
      for (const c of cells.current) {
        c.reqHeat *= Math.exp(-dt * 1.4);
        c.repHeat *= Math.exp(-dt * 1.4);
      }
    };

    const draw = () => {
      const { props: p, token: k } = latest.current;
      const { width, height, cell, x, y, narrow } = box.current;
      const rows = Math.max(1, p.peers.length);
      const reqColor = k.blue;
      const repColor = k.green;
      const peerAt = (i: number): [number, number] =>
        narrow
          ? [(width / rows) * (i + 0.5), 44]
          : [Math.min(260, x * 0.45), y + ((cell * SIDE) / rows) * (i + 0.5)];
      const cellAt = (i: number): [number, number] => [
        x + cell * ((i % SIDE) + 0.5),
        y + cell * (Math.floor(i / SIDE) + 0.5),
      ];
      ctx.clearRect(0, 0, width, height);
      ctx.font = `12.5px ${k.fontFamily}`;
      ctx.fillStyle = k.colorTextSecondary;
      ctx.textAlign = 'left';
      ctx.fillText(p.peersLabel, 0, 14);
      ctx.fillText(p.poolLabel, x, narrow ? y - 10 : 14, width - x);
      cells.current.forEach((c, i) => {
        const [cx, cy] = cellAt(i);
        const s = cell - 2;
        ctx.beginPath();
        ctx.roundRect(cx - s / 2, cy - s / 2, s, s, 3);
        if (p.showReplies && c.repHeat > 0.02) {
          ctx.globalAlpha = c.repHeat * 0.7;
          ctx.fillStyle = repColor;
          ctx.fill();
        }
        if (p.showRequests && c.reqHeat > 0.02) {
          ctx.globalAlpha = c.reqHeat * 0.7;
          ctx.fillStyle = reqColor;
          ctx.fill();
        }
        ctx.globalAlpha = 1;
        ctx.lineWidth = 1;
        ctx.strokeStyle = k.colorBorderSecondary;
        ctx.stroke();
        if (p.showRequests && i === p.heldCell) {
          ctx.strokeStyle = reqColor;
          ctx.lineWidth = 3;
          ctx.stroke();
        }
      });
      for (let i = 0; i < p.peers.length; i += 1) {
        const [cx, cy] = peerAt(i);
        ctx.fillStyle = k.colorTextSecondary;
        if (!narrow) {
          ctx.font = `12px ${k.fontFamilyCode}`;
          ctx.textAlign = 'right';
          ctx.fillText(p.peers[i], cx - 12, cy + 4, cx - 14);
        }
        ctx.beginPath();
        ctx.arc(cx, cy, 4, 0, 7);
        ctx.fill();
      }
      if (calm) return;
      for (const f of flying.current) {
        if (f.t <= 0 || !(f.reply ? p.showReplies : p.showRequests)) continue;
        const from = f.reply ? cellAt(f.cell) : peerAt(f.peer);
        const to = f.reply ? peerAt(f.peer) : cellAt(f.cell);
        const at = (part: number): [number, number] => [
          from[0] + (to[0] - from[0]) * part,
          from[1] + (to[1] - from[1]) * part,
        ];
        const head = at(f.t / FLIGHT_SEC);
        const tail = at(Math.max(0, f.t / FLIGHT_SEC - 0.09));
        ctx.strokeStyle = f.reply ? repColor : reqColor;
        ctx.fillStyle = ctx.strokeStyle;
        ctx.globalAlpha = 0.55;
        ctx.lineWidth = 2;
        ctx.beginPath();
        ctx.moveTo(...tail);
        ctx.lineTo(...head);
        ctx.stroke();
        ctx.globalAlpha = 1;
        ctx.beginPath();
        ctx.arc(head[0], head[1], 2.5, 0, 7);
        ctx.fill();
      }
    };

    let last = performance.now();
    let frame = requestAnimationFrame(function loop(now: number) {
      if (!latest.current.props.paused) step(Math.min(0.1, (now - last) / 1000));
      last = now;
      draw();
      frame = requestAnimationFrame(loop);
    });
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
    };
  }, []);

  const onMove = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const px = e.clientX - rect.left;
    const py = e.clientY - rect.top;
    const { x, y, cell } = box.current;
    const col = Math.floor((px - x) / cell);
    const row = Math.floor((py - y) / cell);
    const i = row * SIDE + col;
    const c = cells.current[i];
    if (col < 0 || row < 0 || col >= SIDE || row >= SIDE || !c?.addr) {
      setTip(null);
      return;
    }
    const lines = [c.addr, ...props.cellInfo(c.requests, c.replies, i === props.heldCell)];
    const { width, height } = box.current;
    const right = Math.max(0, width - px - 40);
    setTip({
      lines,
      place: py > 100 ? { right, bottom: height - py + 14 } : { right, top: py + 18 },
    });
  };

  return (
    <div style={{ position: 'relative' }}>
      <canvas
        ref={canvas}
        role="img"
        aria-label={props.label}
        style={{ display: 'block', width: '100%' }}
        onPointerMove={onMove}
        onPointerLeave={() => setTip(null)}
      />
      {tip && (
        <div
          style={{
            position: 'absolute',
            pointerEvents: 'none',
            ...tip.place,
            background: token.colorBgElevated,
            color: token.colorText,
            border: `1px solid ${token.colorBorderSecondary}`,
            borderRadius: token.borderRadius,
            padding: '6px 10px',
            fontSize: 12.5,
            whiteSpace: 'nowrap',
          }}
        >
          {tip.lines.map((l) => (
            <div key={l}>{l}</div>
          ))}
        </div>
      )}
    </div>
  );
}
