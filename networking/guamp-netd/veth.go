package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

const (
	iflaIfname       = 3
	iflaLinkInfo     = 18
	iflaInfoKind     = 1
	iflaInfoData     = 2
	vethInfoPeer     = 1
	nlaNested        = 1 << 15
	netlinkAlignment = 4
)

func alignNetlink(n int) int {
	return (n + netlinkAlignment - 1) &^ (netlinkAlignment - 1)
}

func appendNetlinkAttr(
	dst []byte,
	kind uint16,
	value []byte,
) ([]byte, error) {
	length := 4 + len(value)

	if length > 65535 {
		return nil, fmt.Errorf("netlink attribute too large")
	}

	start := len(dst)
	total := alignNetlink(length)

	dst = append(dst, make([]byte, total)...)

	order := binary.NativeEndian

	order.PutUint16(dst[start:start+2], uint16(length))
	order.PutUint16(dst[start+2:start+4], kind)

	copy(dst[start+4:start+length], value)

	return dst, nil
}

var vethInterfacePattern = regexp.MustCompile(
	`^[a-zA-Z0-9_-]{1,15}$`,
)

func buildVethMessage(host, guest string) ([]byte, error) {
	return buildVethMessageInNamespace(host, guest, nil)
}

func buildVethMessageInNamespace(host, guest string, namespace *os.File) ([]byte, error) {
	if !vethInterfacePattern.MatchString(host) ||
		!vethInterfacePattern.MatchString(guest) ||
		host == guest ||
		host == "lo" ||
		guest == "lo" {
		return nil, fmt.Errorf("invalid VETH interface names")
	}

	var peerInfo [16]byte
	peerInfo[0] = syscall.AF_UNSPEC

	peer, err := appendNetlinkAttr(
		nil,
		iflaIfname,
		append([]byte(guest), 0),
	)
	if err != nil {
		return nil, err
	}
	if namespace != nil {
		var fd [4]byte
		binary.NativeEndian.PutUint32(fd[:], uint32(namespace.Fd()))
		peer, err = appendNetlinkAttr(peer, iflaNetNSFD, fd[:])
		if err != nil {
			return nil, err
		}
	}

	peer = append(peerInfo[:], peer...)

	var data []byte

	data, err = appendNetlinkAttr(
		data,
		vethInfoPeer|nlaNested,
		peer,
	)
	if err != nil {
		return nil, err
	}

	var linkInfo []byte

	linkInfo, err = appendNetlinkAttr(
		linkInfo,
		iflaInfoKind,
		[]byte("veth\x00"),
	)
	if err != nil {
		return nil, err
	}

	linkInfo, err = appendNetlinkAttr(
		linkInfo,
		iflaInfoData|nlaNested,
		data,
	)
	if err != nil {
		return nil, err
	}

	var attrs []byte

	attrs, err = appendNetlinkAttr(
		attrs,
		iflaIfname,
		append([]byte(host), 0),
	)
	if err != nil {
		return nil, err
	}

	attrs, err = appendNetlinkAttr(
		attrs,
		iflaLinkInfo|nlaNested,
		linkInfo,
	)
	if err != nil {
		return nil, err
	}

	msg := make([]byte, 32+len(attrs))
	order := binary.NativeEndian

	order.PutUint32(msg[0:4], uint32(len(msg)))
	order.PutUint16(msg[4:6], syscall.RTM_NEWLINK)
	order.PutUint16(
		msg[6:8],
		syscall.NLM_F_REQUEST|
			syscall.NLM_F_ACK|
			syscall.NLM_F_CREATE|
			syscall.NLM_F_EXCL,
	)
	order.PutUint32(msg[8:12], 1)

	msg[16] = syscall.AF_UNSPEC

	copy(msg[32:], attrs)

	return msg, nil
}

func CreateVethPair(host, guest string) error {
	msg, err := buildVethMessage(host, guest)
	if err != nil {
		return err
	}
	return sendVethCreateMessage(msg, host, guest)
}

func CreateVethPairInNamespace(host, guest string, namespace *os.File) (VethAcquisitionResult, error) {
	if namespace == nil {
		return VethAcquisitionResult{}, fmt.Errorf("missing Docker namespace descriptor")
	}
	msg, err := buildVethMessageInNamespace(host, guest, namespace)
	if err != nil {
		return VethAcquisitionResult{}, err
	}
	result := VethAcquisitionResult{State: VethCreated, GuestInNamespace: true}
	if err := sendVethCreateMessage(msg, host, guest); err != nil {
		return result, err
	}
	iface, err := net.InterfaceByName(host)
	if err != nil {
		return result, fmt.Errorf("created VETH pair is a recoverable orphan: inspect host ifindex: %w", err)
	}
	if iface.Index <= 0 || iface.MTU <= 0 {
		return result, fmt.Errorf("created VETH pair is a recoverable orphan: invalid host interface identity")
	}
	linkRaw, err := os.ReadFile(filepath.Join("/sys/class/net", host, "iflink"))
	if err != nil {
		return result, fmt.Errorf("created VETH pair is a recoverable orphan: inspect peer ifindex: %w", err)
	}
	peerIndex, err := strconv.Atoi(strings.TrimSpace(string(linkRaw)))
	if err != nil || peerIndex <= 0 {
		return result, fmt.Errorf("created VETH pair is a recoverable orphan: invalid peer ifindex")
	}
	result.HostIndex, result.PeerIndex, result.MTU = iface.Index, peerIndex, iface.MTU
	return result, nil
}

func sendVethCreateMessage(msg []byte, host, guest string) error {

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

		replies, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return err
		}

		for _, reply := range replies {
			if reply.Header.Seq != 1 ||
				reply.Header.Type != syscall.NLMSG_ERROR {
				continue
			}

			if len(reply.Data) < 4 {
				return fmt.Errorf("invalid netlink ACK")
			}

			code := int32(binary.NativeEndian.Uint32(
				reply.Data[:4],
			))

			if code == 0 {
				return nil
			}

			if code > 0 {
				return fmt.Errorf("invalid netlink error: %d", code)
			}

			return fmt.Errorf(
				"creating VETH pair %s/%s: %w",
				host,
				guest,
				syscall.Errno(-code),
			)
		}
	}
}
