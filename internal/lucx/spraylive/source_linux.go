// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0
package spraylive

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// packetSource is a cooked AF_PACKET socket on every interface. It sees requests before nftables
// rewrites them and replies after.
type packetSource struct{ fd int }

func openSource(f []bpf.RawInstruction) (source, error) {
	// Protocol 0 receives nothing until bind, so no packet slips in before the filter.
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if errors.Is(err, unix.EAFNOSUPPORT) {
		return nil, errors.New("the systemd unit forbids packet sockets: update the panel, or add AF_PACKET to RestrictAddressFamilies of x-ui.service")
	}
	if err != nil {
		return nil, fmt.Errorf("packet socket: %w", err)
	}
	s := &packetSource{fd: fd}
	err = s.setFilter(f)
	if err == nil {
		err = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Usec: 500000})
	}
	if err == nil {
		proto := binary.NativeEndian.Uint16(binary.BigEndian.AppendUint16(nil, unix.ETH_P_ALL))
		err = unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: proto})
	}
	if err != nil {
		s.close()
		return nil, fmt.Errorf("packet socket: %w", err)
	}
	return s, nil
}

func (s *packetSource) setFilter(f []bpf.RawInstruction) error {
	prog := make([]unix.SockFilter, len(f))
	for i, r := range f {
		prog[i] = unix.SockFilter{Code: r.Op, Jt: r.Jt, Jf: r.Jf, K: r.K}
	}
	return unix.SetsockoptSockFprog(s.fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER,
		&unix.SockFprog{Len: uint16(len(prog)), Filter: unsafe.SliceData(prog)})
}

func (s *packetSource) read(b []byte) (int, error) {
	n, _, err := unix.Recvfrom(s.fd, b, 0)
	if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) || errors.Is(err, unix.ENETDOWN) {
		return 0, errTimeout
	}
	return n, err
}

func (s *packetSource) close() { _ = unix.Close(s.fd) }
