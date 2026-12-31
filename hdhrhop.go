// hdhrhop — HDHomeRun discovery beyond your LAN.
// An outbound-only HDHomeRun discovery relay for macOS over ZeroTier.
//
// Inspired by udp-proxy-2020 by synfinatic and its contributors:
// https://github.com/synfinatic/udp-proxy-2020
//
// The original proof of concept reused the udp-proxy-2020 Go module and its
// GoPacket dependency. The standalone hdhrhop repository now includes its own
// go.mod. See README.md for prerequisites and complete build instructions.
//
// Build natively on macOS from the hdhrhop repository root:
// go mod tidy
// go mod verify
// CGO_ENABLED=1 go build -trimpath -o hdhrhop ./hdhrhop.go
//
// See THIRD_PARTY_NOTICES.md for upstream attribution and license information.
//
// hdhrhop does not alter routes, firewall rules, or install a background service.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcap"
)

const projectName = "hdhrhop"
const discoveryPort = 65001
const limitedBroadcast = "255.255.255.255"

type routeInfo struct {
	iface   string
	gateway net.IP
}

type ztNetwork struct {
	ID               string   `json:"nwid"`
	Status           string   `json:"status"`
	Type             string   `json:"type"`
	Device           string   `json:"portDeviceName"`
	Assigned         []string `json:"assignedAddresses"`
	BroadcastEnabled *bool    `json:"broadcastEnabled"`
}

type binding struct {
	src, zt   *net.Interface
	srcIPs    map[string]bool
	ip        net.IP
	mask      net.IPMask
	broadcast net.IP
	tuner     net.IP
	networkID string
}

func runCommand(path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", path, strings.Join(args, " "), err)
	}
	return out, nil
}

func routeTo(ip string) (routeInfo, error) {
	out, err := runCommand("/sbin/route", "-n", "get", ip)
	if err != nil {
		return routeInfo{}, err
	}
	var r routeInfo
	for _, line := range strings.Split(string(out), "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch key {
		case "interface":
			r.iface = strings.TrimSpace(val)
		case "gateway":
			r.gateway = net.ParseIP(strings.TrimSpace(val)).To4()
		}
	}
	if r.iface == "" {
		return r, fmt.Errorf("no interface route for %s", ip)
	}
	return r, nil
}

func zeroTierCLI(override string) (string, error) {
	if override != "" {
		return exec.LookPath(override)
	}
	for _, path := range []string{
		"/usr/local/bin/zerotier-cli",
		"/opt/homebrew/bin/zerotier-cli",
		"/Library/Application Support/ZeroTier/One/zerotier-cli",
		"zerotier-cli",
	} {
		if resolved, err := exec.LookPath(path); err == nil {
			return resolved, nil
		}
	}
	return "", errors.New("zerotier-cli not found; supply -zt-cli with its path")
}

func listNetworks(cli string) ([]ztNetwork, error) {
	out, err := runCommand(cli, "-j", "listnetworks")
	if err != nil {
		return nil, err
	}
	var networks []ztNetwork
	if err = json.Unmarshal(out, &networks); err != nil {
		return nil, fmt.Errorf("cannot decode ZeroTier listnetworks JSON: %w", err)
	}
	return networks, nil
}

func interfaceV4(iface *net.Interface) ([]*net.IPNet, error) {
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 ||
		iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) != 6 {
		return nil, fmt.Errorf("%s is not an active Ethernet-like broadcast interface", iface.Name)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	var result []*net.IPNet
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok || ipnet.IP.To4() == nil || len(ipnet.Mask) != net.IPv4len {
			continue
		}
		ip := ipnet.IP.To4()
		if !ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast() {
			continue
		}
		result = append(result, &net.IPNet{IP: ip, Mask: ipnet.Mask})
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("no usable IPv4 address on %s", iface.Name)
	}
	return result, nil
}

func broadcastOf(a *net.IPNet) (net.IP, error) {
	ones, bits := a.Mask.Size()
	if bits != 32 || ones < 1 || ones > 30 {
		return nil, fmt.Errorf("unsupported IPv4 broadcast prefix /%d", ones)
	}
	ip := a.IP.To4()
	out := make(net.IP, net.IPv4len)
	for i := range out {
		out[i] = ip[i] | ^a.Mask[i]
	}
	return out, nil
}

// Only accept an IPv4 address actually assigned by the active ZeroTier network.
func selectZTAddress(addrs []*net.IPNet, n ztNetwork, gateway net.IP) (*net.IPNet, error) {
	var matches []*net.IPNet
	for _, a := range addrs {
		ones, _ := a.Mask.Size()
		if ones < 1 || ones > 30 {
			continue
		}
		if gateway != nil && !a.Contains(gateway) {
			continue
		}
		for _, entry := range n.Assigned {
			ip, cidr, err := net.ParseCIDR(entry)
			if err == nil && a.IP.Equal(ip) && bytes.Equal(a.Mask, cidr.Mask) {
				matches = append(matches, a)
				break
			}
		}
	}
	if len(matches) != 1 {
		return nil, fmt.Errorf("expected one usable ZeroTier IPv4 address for route; found %d", len(matches))
	}
	return matches[0], nil
}

func detect(tuner net.IP, cli string) (binding, error) {
	var b binding
	tRoute, err := routeTo(tuner.String())
	if err != nil {
		return b, err
	}
	srcRoute, err := routeTo(limitedBroadcast)
	if err != nil {
		return b, err
	}
	networks, err := listNetworks(cli)
	if err != nil {
		return b, err
	}
	if tRoute.iface == srcRoute.iface {
		return b, errors.New("tuner and limited broadcast use the same interface; relay is unnecessary or ZeroTier route is missing")
	}
	var peer *ztNetwork
	for i := range networks {
		n := &networks[i]
		if n.Device != "" && n.Device == srcRoute.iface {
			return b, errors.New("limited broadcast already uses a ZeroTier interface; refusing to bridge overlay networks")
		}
		if n.Device == tRoute.iface && n.Status == "OK" {
			if peer != nil {
				return b, errors.New("ambiguous ZeroTier network for tuner route")
			}
			peer = n
		}
	}
	if peer == nil || peer.Type != "PRIVATE" {
		return b, fmt.Errorf("route to %s does not use an active private ZeroTier network", tuner)
	}
	if peer.BroadcastEnabled != nil && !*peer.BroadcastEnabled {
		return b, errors.New("broadcasts disabled on the selected ZeroTier network")
	}
	b.src, err = net.InterfaceByName(srcRoute.iface)
	if err != nil {
		return b, err
	}
	b.zt, err = net.InterfaceByName(tRoute.iface)
	if err != nil {
		return b, err
	}
	srcAddrs, err := interfaceV4(b.src)
	if err != nil {
		return b, err
	}
	ztAddrs, err := interfaceV4(b.zt)
	if err != nil {
		return b, err
	}
	ztAddr, err := selectZTAddress(ztAddrs, *peer, tRoute.gateway)
	if err != nil {
		return b, err
	}
	b.srcIPs = make(map[string]bool)
	for _, a := range srcAddrs {
		b.srcIPs[a.IP.String()] = true
	}
	b.ip, b.mask = ztAddr.IP, ztAddr.Mask
	b.broadcast, err = broadcastOf(ztAddr)
	if err != nil {
		return b, err
	}
	b.tuner, b.networkID = tuner, peer.ID
	return b, nil
}

// Discovery request frames have type 0x0002 and a 4-byte trailing CRC.
// The original payload, including its CRC, is forwarded unchanged.
func isDiscovery(payload []byte) bool {
	return len(payload) >= 8 &&
		binary.BigEndian.Uint16(payload[:2]) == 0x0002 &&
		int(binary.BigEndian.Uint16(payload[2:4]))+8 == len(payload)
}

// Check that the selected interfaces and addresses are still current. No
// route write is ever performed. Restart after a network or interface change.
func (b binding) checkCurrent() error {
	r, err := routeTo(b.tuner.String())
	if err != nil || r.iface != b.zt.Name {
		return errors.New("tuner route changed; restart the relay")
	}
	r, err = routeTo(limitedBroadcast)
	if err != nil || r.iface != b.src.Name {
		return errors.New("limited broadcast route changed; restart the relay")
	}
	for _, iface := range []*net.Interface{b.zt, b.src} {
		current, err := net.InterfaceByName(iface.Name)
		if err != nil || current.Index != iface.Index ||
			!bytes.Equal(current.HardwareAddr, iface.HardwareAddr) ||
			current.Flags&net.FlagUp == 0 {
			return fmt.Errorf("interface %s changed; restart the relay", iface.Name)
		}
		addrs, err := interfaceV4(current)
		if err != nil {
			return err
		}
		if iface.Name == b.zt.Name {
			found := false
			for _, a := range addrs {
				if a.IP.Equal(b.ip) && bytes.Equal(a.Mask, b.mask) {
					found = true
				}
			}
			if !found {
				return errors.New("ZeroTier address changed; restart the relay")
			}
		} else {
			currentIPs := make(map[string]bool)
			for _, a := range addrs {
				currentIPs[a.IP.String()] = true
			}
			if len(currentIPs) != len(b.srcIPs) {
				return errors.New("local IPv4 addresses changed; restart the relay")
			}
			for ip := range b.srcIPs {
				if !currentIPs[ip] {
					return errors.New("local IPv4 addresses changed; restart the relay")
				}
			}
		}
	}
	return nil
}

func (b binding) captureFilter() string {
	var hosts []string
	for ip := range b.srcIPs {
		hosts = append(hosts, "src host "+ip)
	}
	return fmt.Sprintf("ip and udp and dst host %s and dst port %d and (%s)",
		limitedBroadcast, discoveryPort, strings.Join(hosts, " or "))
}

func (b binding) relay() error {
	in, err := pcap.OpenLive(b.src.Name, 65535, false, 100*time.Millisecond)
	if err != nil {
		return fmt.Errorf("open capture on %s: %w", b.src.Name, err)
	}
	defer in.Close()
	if in.LinkType() != layers.LinkTypeEthernet {
		return fmt.Errorf("unsupported capture link type: %s", in.LinkType())
	}
	if err := in.SetDirection(pcap.DirectionOut); err != nil {
		return fmt.Errorf("cannot restrict capture to outbound traffic: %w", err)
	}
	if err := in.SetBPFFilter(b.captureFilter()); err != nil {
		return fmt.Errorf("cannot install restrictive capture filter: %w", err)
	}
	out, err := pcap.OpenLive(b.zt.Name, 65535, false, 100*time.Millisecond)
	if err != nil {
		return fmt.Errorf("open ZeroTier injection handle: %w", err)
	}
	defer out.Close()
	if out.LinkType() != layers.LinkTypeEthernet {
		return fmt.Errorf("unsupported ZeroTier link type: %s", out.LinkType())
	}
	log.Printf("Listening for local HDHomeRun discovery on %s; Ctrl+C to stop", b.src.Name)

	for {
		data, _, err := in.ReadPacketData()
		if err != nil {
			if err == pcap.NextErrorTimeoutExpired {
				continue
			}
			return err
		}
		packet := gopacket.NewPacket(data, layers.LayerTypeEthernet, gopacket.Default)
		ip, ok := packet.Layer(layers.LayerTypeIPv4).(*layers.IPv4)
		if !ok || !b.srcIPs[ip.SrcIP.String()] || !ip.DstIP.Equal(net.IPv4bcast) ||
			ip.FragOffset != 0 || ip.Flags&layers.IPv4MoreFragments != 0 {
			continue
		}
		udp, ok := packet.Layer(layers.LayerTypeUDP).(*layers.UDP)
		if !ok || udp.DstPort != discoveryPort || udp.SrcPort == 0 ||
			!isDiscovery(udp.Payload) {
			continue
		}
		if err := b.checkCurrent(); err != nil {
			return err
		}
		eth := layers.Ethernet{
			SrcMAC: b.zt.HardwareAddr, DstMAC: net.HardwareAddr{255, 255, 255, 255, 255, 255},
			EthernetType: layers.EthernetTypeIPv4,
		}
		newIP := layers.IPv4{
			Version: 4, TTL: ip.TTL, Id: ip.Id, Protocol: layers.IPProtocolUDP,
			SrcIP: b.ip, DstIP: b.broadcast,
		}
		newUDP := layers.UDP{SrcPort: udp.SrcPort, DstPort: udp.DstPort}
		if err := newUDP.SetNetworkLayerForChecksum(&newIP); err != nil {
			return err
		}
		buf := gopacket.NewSerializeBuffer()
		if err := gopacket.SerializeLayers(buf,
			gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
			&eth, &newIP, &newUDP, gopacket.Payload(udp.Payload)); err != nil {
			return err
		}
		if err := out.WritePacketData(buf.Bytes()); err != nil {
			return fmt.Errorf("inject discovery on %s: %w", b.zt.Name, err)
		}
		log.Printf("Forwarded discovery %s:%d -> %s:%d via %s (original source %s)",
			b.ip, udp.SrcPort, b.broadcast, udp.DstPort, b.zt.Name, ip.SrcIP)
	}
}

func main() {
	log.SetPrefix("[" + projectName + "] ")
	log.SetFlags(log.LstdFlags)
	tunerText := flag.String("tuner", "", "private IPv4 address of the remote HDHomeRun (required; selects the ZeroTier route)")
	cliPath := flag.String("zt-cli", "", "optional path to zerotier-cli")
	check := flag.Bool("check", false, "detect and print interfaces without opening packet handles")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "%s — HDHomeRun discovery beyond your LAN.\n\n", projectName)
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s --tuner <private IPv4 address> [options]\n", projectName)
		flag.PrintDefaults()
	}
	flag.Parse()
	if runtime.GOOS != "darwin" {
		log.Fatalf("%s is intended for macOS", projectName)
	}
	tuner := net.ParseIP(*tunerText).To4()
	if tuner == nil || !tuner.IsPrivate() {
		log.Fatal("specify the remote HDHomeRun's private IPv4 address using -tuner")
	}
	if os.Geteuid() != 0 {
		log.Fatal("run with sudo to access ZeroTier status and macOS packet capture")
	}
	cli, err := zeroTierCLI(*cliPath)
	if err != nil {
		log.Fatal(err)
	}
	b, err := detect(tuner, cli)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Tuner route: %s via %s", tuner, b.zt.Name)
	log.Printf("Local broadcast interface: %s", b.src.Name)
	log.Printf("ZeroTier source: %s, directed broadcast: %s", b.ip, b.broadcast)
	log.Printf("Capture filter: %s", b.captureFilter())
	log.Printf("Only outbound HDHomeRun discovery is relayed; no reverse bridging or routing changes")
	if *check {
		log.Print("Preflight complete; no packet handles were opened")
		return
	}
	if err := b.relay(); err != nil {
		log.Fatal(err)
	}
}
