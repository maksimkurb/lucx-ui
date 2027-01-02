// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
// Package spraylive samples the packets of one inbound lane for the live map of the panel. It reads
// headers only, and only while somebody looks at the page.
package spraylive

import (
	"encoding/binary"
	"fmt"
	"net/netip"

	"golang.org/x/net/bpf"
)

const (
	// snapLen covers the longest IPv4 header with UDP; payload never leaves the kernel on IPv6.
	snapLen     = 68
	protoUDP    = 17
	maxPrefixes = 80
)

// Client is one client pool: a peer address inside Prefixes belongs to Key.
type Client struct {
	Key      string
	Name     string
	Prefixes []netip.Prefix
}

// Config selects the packets of a lane: the pool prefixes and the server port range.
type Config struct {
	Prefixes  []netip.Prefix
	PortStart int
	PortEnd   int
	Clients   []Client
}

// buildFilter accepts UDP from or to the pool on the lane ports, one packet of divisor at random.
func buildFilter(cfg Config, divisor uint32) ([]bpf.RawInstruction, error) {
	prog, err := filterProgram(cfg, divisor)
	if err != nil {
		return nil, err
	}
	return bpf.Assemble(prog)
}

func filterProgram(cfg Config, divisor uint32) ([]bpf.Instruction, error) {
	if len(cfg.Prefixes) == 0 || len(cfg.Prefixes) > maxPrefixes {
		return nil, fmt.Errorf("the live map needs a pool of 1 to %d prefixes, this one has %d", maxPrefixes, len(cfg.Prefixes))
	}
	var prog []bpf.Instruction
	for _, p := range cfg.Prefixes {
		prog = append(prog, filterBlock(p, cfg, false, divisor)...)
		prog = append(prog, filterBlock(p, cfg, true, divisor)...)
	}
	return append(prog, bpf.RetConstant{Val: 0}), nil
}

// filterBlock matches one prefix in one direction; every mismatch jumps behind the block.
func filterBlock(p netip.Prefix, cfg Config, reply bool, divisor uint32) []bpf.Instruction {
	version, protoOff, addrOff := uint32(0x60), uint32(6), uint32(24)
	if p.Addr().Is4() {
		version, protoOff, addrOff = 0x40, 9, 16
	}
	portOff := uint32(2)
	if reply {
		addrOff -= uint32(len(p.Addr().AsSlice()))
		portOff = 0
	}
	var b []bpf.Instruction
	var exits []int
	skipIf := func(c bpf.JumpTest, v uint32) {
		exits = append(exits, len(b))
		b = append(b, bpf.JumpIf{Cond: c, Val: v})
	}
	b = append(b, bpf.LoadAbsolute{Off: 0, Size: 1}, bpf.ALUOpConstant{Op: bpf.ALUOpAnd, Val: 0xf0})
	skipIf(bpf.JumpNotEqual, version)
	b = append(b, bpf.LoadAbsolute{Off: protoOff, Size: 1})
	skipIf(bpf.JumpNotEqual, protoUDP)
	if version == 0x40 {
		b = append(b, bpf.LoadAbsolute{Off: 6, Size: 2})
		skipIf(bpf.JumpBitsSet, 0x1fff)
	}
	raw := p.Masked().Addr().AsSlice()
	for i, bits := 0, p.Bits(); bits > 0; i, bits = i+4, bits-32 {
		b = append(b, bpf.LoadAbsolute{Off: addrOff + uint32(i), Size: 4})
		if bits < 32 {
			b = append(b, bpf.ALUOpConstant{Op: bpf.ALUOpAnd, Val: ^uint32(0) << (32 - bits)})
		}
		skipIf(bpf.JumpNotEqual, binary.BigEndian.Uint32(raw[i:]))
	}
	if version == 0x40 {
		b = append(b, bpf.LoadMemShift{Off: 0}, bpf.LoadIndirect{Off: portOff, Size: 2})
	} else {
		b = append(b, bpf.LoadAbsolute{Off: 40 + portOff, Size: 2})
	}
	skipIf(bpf.JumpLessThan, uint32(cfg.PortStart))
	skipIf(bpf.JumpGreaterThan, uint32(cfg.PortEnd))
	if divisor > 1 {
		b = append(b, bpf.LoadExtension{Num: bpf.ExtRand}, bpf.ALUOpConstant{Op: bpf.ALUOpMod, Val: divisor})
		skipIf(bpf.JumpNotEqual, 0)
	}
	b = append(b, bpf.RetConstant{Val: snapLen})
	for _, i := range exits {
		j := b[i].(bpf.JumpIf)
		j.SkipTrue = uint8(len(b) - i - 1)
		b[i] = j
	}
	return b
}

// header is the part of a sampled packet the map shows.
type header struct {
	src, dst netip.AddrPort
	size     int
}

func parseHeader(b []byte) (header, bool) {
	var h header
	var src, dst netip.Addr
	off := 0
	switch {
	case len(b) >= 48 && b[0]>>4 == 6 && b[6] == protoUDP:
		src, _ = netip.AddrFromSlice(b[8:24])
		dst, _ = netip.AddrFromSlice(b[24:40])
		off = 40
	case len(b) >= 28 && b[0]>>4 == 4 && b[9] == protoUDP:
		src, _ = netip.AddrFromSlice(b[12:16])
		dst, _ = netip.AddrFromSlice(b[16:20])
		off = int(b[0]&0x0f) * 4
	default:
		return h, false
	}
	if off < 20 || len(b) < off+8 {
		return h, false
	}
	h.src = netip.AddrPortFrom(src, binary.BigEndian.Uint16(b[off:]))
	h.dst = netip.AddrPortFrom(dst, binary.BigEndian.Uint16(b[off+2:]))
	h.size = max(int(binary.BigEndian.Uint16(b[off+4:]))-8, 0)
	return h, true
}
