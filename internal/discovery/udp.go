package discovery

import (
	"context"
	"net"
	"strconv"
	"syscall"
)

// ListenUDPShared listens on a UDP port with SO_REUSEADDR, so the port can be
// shared with other programs that listen for the same broadcasts (e.g. a slicer).
func ListenUDPShared(port int) (net.PacketConn, error) {
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var serr error
			err := c.Control(func(fd uintptr) { serr = setReuse(fd) })
			if err != nil {
				return err
			}
			return serr
		},
	}
	return lc.ListenPacket(context.Background(), "udp4", ":"+strconv.Itoa(port))
}
