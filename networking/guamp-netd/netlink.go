package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"syscall"
)

const (
	iflaNetNSFD = 28
)

func MoveLinkToNamespace(
	name string,
	namespace *os.File,
) error {
	if namespace == nil {
		return fmt.Errorf("missing namespace descriptor")
	}

	iface, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}

	fd, err := syscall.Socket(
		syscall.AF_NETLINK,
		syscall.SOCK_RAW|syscall.SOCK_CLOEXEC,
		syscall.NETLINK_ROUTE,
	)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)

	timeout := syscall.Timeval{Sec: 5}

	if err := syscall.SetsockoptTimeval(
		fd,
		syscall.SOL_SOCKET,
		syscall.SO_RCVTIMEO,
		&timeout,
	); err != nil {
		return err
	}

	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{
		Family: syscall.AF_NETLINK,
	}); err != nil {
		return err
	}

	order := binary.NativeEndian

	// Netlink header: 16 bytes.
	// ifinfomsg: 16 bytes.
	// IFLA_NET_NS_FD attribute: 8 bytes.
	msg := make([]byte, 40)

	order.PutUint32(msg[0:4], uint32(len(msg)))
	order.PutUint16(msg[4:6], syscall.RTM_NEWLINK)
	order.PutUint16(
		msg[6:8],
		syscall.NLM_F_REQUEST|syscall.NLM_F_ACK,
	)
	order.PutUint32(msg[8:12], 1)

	msg[16] = syscall.AF_UNSPEC

	order.PutUint32(
		msg[20:24],
		uint32(iface.Index),
	)

	order.PutUint16(msg[32:34], 8)
	order.PutUint16(msg[34:36], iflaNetNSFD)
	order.PutUint32(
		msg[36:40],
		uint32(namespace.Fd()),
	)

	if err := syscall.Sendto(
		fd,
		msg,
		0,
		&syscall.SockaddrNetlink{
			Family: syscall.AF_NETLINK,
		},
	); err != nil {
		return err
	}

	buf := make([]byte, 65536)

	for {
		n, sender, err := syscall.Recvfrom(fd, buf, 0)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}

		addr, ok := sender.(*syscall.SockaddrNetlink)
		if !ok || addr.Pid != 0 {
			continue
		}

		messages, err := syscall.ParseNetlinkMessage(
			buf[:n],
		)
		if err != nil {
			return err
		}

		for _, reply := range messages {
			if reply.Header.Seq != 1 {
				continue
			}

			if reply.Header.Type != syscall.NLMSG_ERROR {
				continue
			}

			if len(reply.Data) < 4 {
				return fmt.Errorf("invalid netlink ACK")
			}

			code := int32(
				order.Uint32(reply.Data[:4]),
			)

			if code == 0 {
				return nil
			}

			if code > 0 {
				return fmt.Errorf("invalid netlink error: %d", code)
			}

			return fmt.Errorf(
				"moving interface %s: %w",
				name,
				syscall.Errno(-code),
			)
		}
	}
}
