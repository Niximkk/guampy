package main

import (
	"encoding/binary"
	"os"
	"testing"
)

func parseAttrs(t *testing.T, data []byte) map[uint16][]byte {
	t.Helper()

	result := make(map[uint16][]byte)

	for len(data) > 0 {
		if len(data) < 4 {
			t.Fatal("truncated netlink attribute")
		}

		length := int(binary.NativeEndian.Uint16(data[:2]))
		kind := binary.NativeEndian.Uint16(data[2:4])

		if length < 4 || length > len(data) {
			t.Fatalf("invalid attribute length: %d", length)
		}

		if _, exists := result[kind&0x3fff]; exists {
			t.Fatalf("duplicate attribute: %d", kind)
		}

		result[kind&0x3fff] = data[4:length]

		aligned := alignNetlink(length)
		if aligned > len(data) {
			if length != len(data) {
				t.Fatal("invalid attribute alignment")
			}
			break
		}

		data = data[aligned:]
	}

	return result
}

func TestBuildVethMessagePlacesPeerInNamespace(t *testing.T) {
	namespace, err := os.CreateTemp(t.TempDir(), "netns")
	if err != nil {
		t.Fatal(err)
	}
	defer namespace.Close()
	msg, err := buildVethMessageInNamespace("guamp-host", "guamp-wan", namespace)
	if err != nil {
		t.Fatal(err)
	}
	attrs := parseAttrs(t, msg[32:])
	linkInfo := parseAttrs(t, attrs[iflaLinkInfo])
	infoData := parseAttrs(t, linkInfo[iflaInfoData])
	peer := infoData[vethInfoPeer]
	peerAttrs := parseAttrs(t, peer[16:])
	fdRaw := peerAttrs[iflaNetNSFD]
	if len(fdRaw) != 4 || binary.NativeEndian.Uint32(fdRaw) != uint32(namespace.Fd()) {
		t.Fatalf("peer namespace FD mismatch: %v", fdRaw)
	}
}

func TestBuildVethMessageStructure(t *testing.T) {
	msg, err := buildVethMessage("guamp-host", "guamp-wan")
	if err != nil {
		t.Fatal(err)
	}

	if int(binary.NativeEndian.Uint32(msg[:4])) != len(msg) {
		t.Fatal("invalid message length")
	}

	if binary.NativeEndian.Uint16(msg[4:6]) != 16 {
		t.Fatal("expected RTM_NEWLINK")
	}

	attrs := parseAttrs(t, msg[32:])

	ifname := attrs[iflaIfname]
	if string(ifname) != "guamp-host\x00" {
		t.Fatalf("unexpected host interface: %q", ifname)
	}

	linkInfo := parseAttrs(t, attrs[iflaLinkInfo])

	if string(linkInfo[iflaInfoKind]) != "veth\x00" {
		t.Fatal("invalid link kind")
	}

	infoData := parseAttrs(t, linkInfo[iflaInfoData])
	peer := infoData[vethInfoPeer]

	if len(peer) < 16 {
		t.Fatal("missing peer ifinfomsg")
	}

	peerAttrs := parseAttrs(t, peer[16:])

	if string(peerAttrs[iflaIfname]) != "guamp-wan\x00" {
		t.Fatal("invalid guest interface name")
	}
}

func TestBuildVethMessageFlags(t *testing.T) {
	msg, err := buildVethMessage("guamp-host", "guamp-wan")
	if err != nil {
		t.Fatal(err)
	}

	flags := binary.NativeEndian.Uint16(msg[6:8])

	required := uint16(1 | 4 | 0x400 | 0x200)

	if flags&required != required {
		t.Fatalf("missing required flags: %#x", flags)
	}
}

func TestBuildVethMessageRejectsInvalidNames(t *testing.T) {
	tests := [][2]string{
		{"", "guamp-wan"},
		{"guamp-host", ""},
		{"lo", "guamp-wan"},
		{"guamp-host", "lo"},
		{"guamp-host", "guamp-host"},
		{"interface-name-too-long", "guamp-wan"},
		{"guamp/host", "guamp-wan"},
		{"guamp:host", "guamp-wan"},
		{"guamp host", "guamp-wan"},
	}

	for _, pair := range tests {
		if _, err := buildVethMessage(pair[0], pair[1]); err == nil {
			t.Errorf("expected rejection: %q / %q", pair[0], pair[1])
		}
	}
}
