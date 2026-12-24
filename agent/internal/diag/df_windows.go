//go:build windows

package diag

import (
	"errors"
	"net"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	winIPDontFragment   = 14
	winIPv6DontFragment = 14
	wsaEMsgSize         = syscall.Errno(10040)
)

func setDontFragment(conn *net.UDPConn, isV6 bool) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		if isV6 {
			sockErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IPV6, winIPv6DontFragment, 1)
		} else {
			sockErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, winIPDontFragment, 1)
		}
	}); err != nil {
		return err
	}
	return sockErr
}

func isMsgSizeErr(err error) bool {
	if errors.Is(err, wsaEMsgSize) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "message sent on a datagram socket was larger") || strings.Contains(msg, "emsgsize")
}
