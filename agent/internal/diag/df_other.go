//go:build !linux && !windows

package diag

import (
	"net"
	"strings"
)

func setDontFragment(_ *net.UDPConn, _ bool) error {
	return nil
}

func isMsgSizeErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "message too long") || strings.Contains(msg, "emsgsize")
}
