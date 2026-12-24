//go:build linux

package diag

import (
	"errors"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

func setDontFragment(conn *net.UDPConn, isV6 bool) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		if isV6 {
			sockErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, unix.IPV6_PMTUDISC_DO)
		} else {
			sockErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, unix.IP_PMTUDISC_DO)
		}
	}); err != nil {
		return err
	}
	return sockErr
}

func isMsgSizeErr(err error) bool {
	return errors.Is(err, syscall.EMSGSIZE)
}
