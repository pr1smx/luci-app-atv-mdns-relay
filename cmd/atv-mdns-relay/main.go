package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	dnsTypeA     = 1
	dnsTypeCNAME = 5
	dnsTypePTR   = 12
	dnsTypeTXT   = 16
	dnsTypeAAAA  = 28
	dnsTypeSRV   = 33
	dnsTypeOPT   = 41
	dnsTypeNSEC  = 47

	soReusePort = 15
)

type dnsQuestion struct {
	Name  string
	Type  uint16
	Class uint16
}

type dnsRR struct {
	Name  string
	Type  uint16
	Class uint16
	TTL   uint32
	RData []byte
}

type dnsMessage struct {
	ID          uint16
	Flags       uint16
	Questions   []dnsQuestion
	Answers     []dnsRR
	Authorities []dnsRR
	Additionals []dnsRR
}

func readDNSName(pkt []byte, offset int) (string, int, error) {
	var labels []string
	visited := 0
	jumped := false
	endOffset := offset

	for {
		if offset >= len(pkt) {
			return "", 0, errors.New("dns name truncated")
		}
		l := int(pkt[offset])
		if l == 0 {
			if !jumped {
				endOffset = offset + 1
			}
			break
		}
		if l&0xC0 == 0xC0 {
			if offset+1 >= len(pkt) {
				return "", 0, errors.New("dns pointer truncated")
			}
			ptr := int(binary.BigEndian.Uint16(pkt[offset:offset+2]) & 0x3FFF)
			if !jumped {
				endOffset = offset + 2
				jumped = true
			}
			offset = ptr
			visited++
			if visited > 32 {
				return "", 0, errors.New("dns pointer loop")
			}
			continue
		}
		if l&0xC0 != 0 {
			return "", 0, fmt.Errorf("invalid label length byte: 0x%x", l)
		}
		offset++
		if offset+l > len(pkt) {
			return "", 0, errors.New("dns label truncated")
		}
		labels = append(labels, string(pkt[offset:offset+l]))
		offset += l
	}
	return strings.Join(labels, "."), endOffset, nil
}

func writeDNSName(buf *bytes.Buffer, name string) {
	name = strings.TrimSuffix(name, ".")
	if name == "" {
		buf.WriteByte(0)
		return
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) > 63 {
			label = label[:63]
		}
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0)
}

func parseDNSMessage(pkt []byte) (*dnsMessage, error) {
	if len(pkt) < 12 {
		return nil, errors.New("packet too short")
	}
	msg := &dnsMessage{
		ID:    binary.BigEndian.Uint16(pkt[0:2]),
		Flags: binary.BigEndian.Uint16(pkt[2:4]),
	}
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	nsCount := int(binary.BigEndian.Uint16(pkt[8:10]))
	arCount := int(binary.BigEndian.Uint16(pkt[10:12]))

	off := 12
	for i := 0; i < qdCount; i++ {
		name, next, err := readDNSName(pkt, off)
		if err != nil {
			return nil, err
		}
		if next+4 > len(pkt) {
			return nil, errors.New("question truncated")
		}
		msg.Questions = append(msg.Questions, dnsQuestion{
			Name:  name,
			Type:  binary.BigEndian.Uint16(pkt[next : next+2]),
			Class: binary.BigEndian.Uint16(pkt[next+2 : next+4]),
		})
		off = next + 4
	}

	parseRRs := func(count int) ([]dnsRR, error) {
		out := make([]dnsRR, 0, count)
		for i := 0; i < count; i++ {
			name, next, err := readDNSName(pkt, off)
			if err != nil {
				return nil, err
			}
			if next+10 > len(pkt) {
				return nil, errors.New("rr header truncated")
			}
			rtype := binary.BigEndian.Uint16(pkt[next : next+2])
			rclass := binary.BigEndian.Uint16(pkt[next+2 : next+4])
			ttl := binary.BigEndian.Uint32(pkt[next+4 : next+8])
			rdlen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
			rstart := next + 10
			rend := rstart + rdlen
			if rend > len(pkt) {
				return nil, errors.New("rr rdata truncated")
			}

			// Expand compressed domain names inside rdata so re-serialization stays valid.
			var expanded []byte
			switch rtype {
			case dnsTypePTR, dnsTypeCNAME:
				target, _, err := readDNSName(pkt, rstart)
				if err != nil {
					return nil, err
				}
				var b bytes.Buffer
				writeDNSName(&b, target)
				expanded = b.Bytes()
			case dnsTypeSRV:
				if rdlen < 7 {
					return nil, errors.New("srv rdata too short")
				}
				target, _, err := readDNSName(pkt, rstart+6)
				if err != nil {
					return nil, err
				}
				var b bytes.Buffer
				b.Write(pkt[rstart : rstart+6])
				writeDNSName(&b, target)
				expanded = b.Bytes()
			default:
				expanded = append([]byte(nil), pkt[rstart:rend]...)
			}

			out = append(out, dnsRR{
				Name:  name,
				Type:  rtype,
				Class: rclass,
				TTL:   ttl,
				RData: expanded,
			})
			off = rend
		}
		return out, nil
	}

	var err error
	if msg.Answers, err = parseRRs(anCount); err != nil {
		return nil, err
	}
	if msg.Authorities, err = parseRRs(nsCount); err != nil {
		return nil, err
	}
	if msg.Additionals, err = parseRRs(arCount); err != nil {
		return nil, err
	}
	return msg, nil
}

func serializeDNSMessage(msg *dnsMessage) []byte {
	var buf bytes.Buffer
	hdr := make([]byte, 12)
	binary.BigEndian.PutUint16(hdr[0:2], msg.ID)
	binary.BigEndian.PutUint16(hdr[2:4], msg.Flags)
	binary.BigEndian.PutUint16(hdr[4:6], uint16(len(msg.Questions)))
	binary.BigEndian.PutUint16(hdr[6:8], uint16(len(msg.Answers)))
	binary.BigEndian.PutUint16(hdr[8:10], uint16(len(msg.Authorities)))
	binary.BigEndian.PutUint16(hdr[10:12], uint16(len(msg.Additionals)))
	buf.Write(hdr)

	for _, q := range msg.Questions {
		writeDNSName(&buf, q.Name)
		tmp := make([]byte, 4)
		binary.BigEndian.PutUint16(tmp[0:2], q.Type)
		binary.BigEndian.PutUint16(tmp[2:4], q.Class)
		buf.Write(tmp)
	}

	writeRRs := func(rrs []dnsRR) {
		tmp := make([]byte, 10)
		for _, rr := range rrs {
			writeDNSName(&buf, rr.Name)
			binary.BigEndian.PutUint16(tmp[0:2], rr.Type)
			binary.BigEndian.PutUint16(tmp[2:4], rr.Class)
			binary.BigEndian.PutUint32(tmp[4:8], rr.TTL)
			binary.BigEndian.PutUint16(tmp[8:10], uint16(len(rr.RData)))
			buf.Write(tmp)
			buf.Write(rr.RData)
		}
	}
	writeRRs(msg.Answers)
	writeRRs(msg.Authorities)
	writeRRs(msg.Additionals)
	return buf.Bytes()
}

func filterResponseRRs(rrs []dnsRR, targetIP net.IP) []dnsRR {
	out := make([]dnsRR, 0, len(rrs))
	t4 := targetIP.To4()
	for _, rr := range rrs {
		switch rr.Type {
		case dnsTypeAAAA, dnsTypeNSEC, dnsTypeOPT:
			// Drop IPv6 AAAA (fe80:: / WAN v6 unreachable across v4 WG), NSEC, OPT.
			continue
		case dnsTypeA:
			if len(rr.RData) != 4 || t4 == nil || !bytes.Equal(rr.RData, t4) {
				continue
			}
			out = append(out, rr)
		default:
			out = append(out, rr)
		}
	}
	return out
}

func sanitizeATVResponse(pkt []byte, targetIP net.IP) ([]byte, string, bool) {
	msg, err := parseDNSMessage(pkt)
	if err != nil {
		return nil, "", false
	}
	// Must be a DNS response (QR bit = 0x8000).
	if msg.Flags&0x8000 == 0 {
		return nil, "", false
	}
	msg.Questions = nil // mDNS responses should not echo questions.
	msg.Answers = filterResponseRRs(msg.Answers, targetIP)
	msg.Authorities = filterResponseRRs(msg.Authorities, targetIP)
	msg.Additionals = filterResponseRRs(msg.Additionals, targetIP)

	total := len(msg.Answers) + len(msg.Authorities) + len(msg.Additionals)
	if total == 0 {
		return nil, "", false
	}

	var names []string
	for _, rr := range msg.Answers {
		names = append(names, fmt.Sprintf("%s(t=%d)", rr.Name, rr.Type))
		if len(names) >= 4 {
			break
		}
	}
	return serializeDNSMessage(msg), strings.Join(names, ", "), true
}

func matchQueryServices(pkt []byte, patterns []string) ([]byte, string, bool) {
	msg, err := parseDNSMessage(pkt)
	if err != nil {
		return nil, "", false
	}
	// Must be a query (QR == 0) with at least one question.
	if msg.Flags&0x8000 != 0 || len(msg.Questions) == 0 {
		return nil, "", false
	}
	var matched []dnsQuestion
	var summary []string
	for _, q := range msg.Questions {
		if q.Type == dnsTypeAAAA {
			continue
		}
		lower := strings.ToLower(q.Name)
		for _, p := range patterns {
			if strings.Contains(lower, p) {
				// Clear QU bit so response comes via multicast/standard; keep class IN.
				q.Class = q.Class & 0x7FFF
				matched = append(matched, q)
				summary = append(summary, fmt.Sprintf("%s(t=%d)", q.Name, q.Type))
				break
			}
		}
	}
	if len(matched) == 0 {
		return nil, "", false
	}
	outMsg := &dnsMessage{
		ID:        0,
		Flags:     0,
		Questions: matched,
	}
	return serializeDNSMessage(outMsg), strings.Join(summary, ", "), true
}

func buildProbeQuery(questions []dnsQuestion) []byte {
	msg := &dnsMessage{
		ID:        0,
		Flags:     0,
		Questions: questions,
	}
	return serializeDNSMessage(msg)
}

func getIfaceIPv4(ifaceName string) (*net.Interface, net.IP, *net.IPNet, error) {
	ifi, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil, nil, nil, err
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil, nil, nil, err
	}
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipn.IP.To4()
		if ip4 != nil {
			return ifi, ip4, ipn, nil
		}
	}
	return nil, nil, nil, fmt.Errorf("no IPv4 address on interface %s", ifaceName)
}

func openMDNSSocket(ifaceIP net.IP) (int, error) {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, syscall.IPPROTO_UDP)
	if err != nil {
		return -1, err
	}
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("set SO_REUSEADDR: %w", err)
	}
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, soReusePort, 1); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("set SO_REUSEPORT: %w", err)
	}
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 255); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("set IP_MULTICAST_TTL: %w", err)
	}
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 0); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("set IP_MULTICAST_LOOP: %w", err)
	}
	var ip4 [4]byte
	copy(ip4[:], ifaceIP.To4())
	if err := syscall.SetsockoptInet4Addr(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, ip4); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("set IP_MULTICAST_IF: %w", err)
	}
	mreq := &syscall.IPMreq{
		Multiaddr: [4]byte{224, 0, 0, 251},
		Interface: ip4,
	}
	if err := syscall.SetsockoptIPMreq(fd, syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, mreq); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("set IP_ADD_MEMBERSHIP: %w", err)
	}
	sa := &syscall.SockaddrInet4{Port: 5353}
	if err := syscall.Bind(fd, sa); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("bind :5353: %w", err)
	}
	return fd, nil
}

type cacheEntry struct {
	data []byte
	ts   time.Time
}

func main() {
	mode := flag.String("mode", "", "source (Apple TV side) or client (iPhone side)")
	ifaceName := flag.String("iface", "br-lan", "LAN interface name")
	targetStr := flag.String("target", "", "Apple TV IPv4 address (required in source mode)")
	tunnelListen := flag.String("tunnel", ":5354", "UDP listen address for tunnel")
	peerAddrStr := flag.String("peer", "", "Peer tunnel ip:port over WireGuard")
	servicesStr := flag.String("services", "_companion-link,_mediaremotetv,_airplay,_raop,_appletv,_touch-able,_services._dns-sd", "Comma-separated query substrings (client mode)")
	verbose := flag.Bool("verbose", false, "Log relayed packets")
	flag.Parse()

	if *mode != "source" && *mode != "client" {
		log.Fatalf("invalid -mode %q (must be source or client)", *mode)
	}
	if *peerAddrStr == "" {
		log.Fatal("-peer is required")
	}

	var targetIP net.IP
	if *mode == "source" {
		targetIP = net.ParseIP(*targetStr).To4()
		if targetIP == nil {
			log.Fatalf("invalid -target IP %q", *targetStr)
		}
	}

	_, ifaceIP, ifaceNet, err := getIfaceIPv4(*ifaceName)
	if err != nil {
		log.Fatalf("interface %s: %v", *ifaceName, err)
	}

	peerUDP, err := net.ResolveUDPAddr("udp4", *peerAddrStr)
	if err != nil {
		log.Fatalf("resolve peer %s: %v", *peerAddrStr, err)
	}

	tunnelAddr, err := net.ResolveUDPAddr("udp4", *tunnelListen)
	if err != nil {
		log.Fatalf("resolve tunnel %s: %v", *tunnelListen, err)
	}
	tunnelConn, err := net.ListenUDP("udp4", tunnelAddr)
	if err != nil {
		log.Fatalf("listen tunnel %s: %v", *tunnelListen, err)
	}
	defer tunnelConn.Close()

	mdnsFD, err := openMDNSSocket(ifaceIP)
	if err != nil {
		log.Fatalf("open mDNS socket on %s (%s): %v", *ifaceName, ifaceIP, err)
	}
	defer syscall.Close(mdnsFD)

	mdnsDst := &syscall.SockaddrInet4{Port: 5353, Addr: [4]byte{224, 0, 0, 251}}

	var patterns []string
	for _, p := range strings.Split(*servicesStr, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "" {
			patterns = append(patterns, p)
		}
	}

	log.Printf("atv-mdns-relay started: mode=%s iface=%s(%s) tunnel=%s peer=%s target=%s verbose=%v",
		*mode, *ifaceName, ifaceIP, *tunnelListen, peerUDP, *targetStr, *verbose)

	// Cache for client mode (replays recent sanitized Apple TV responses on matching queries).
	var cacheMu sync.Mutex
	respCache := make(map[string]cacheEntry)

	// Goroutine: receive packets from WireGuard tunnel.
	go func() {
		buf := make([]byte, 9000)
		for {
			n, from, err := tunnelConn.ReadFromUDP(buf)
			if err != nil {
				log.Printf("tunnel read err: %v", err)
				time.Sleep(200 * time.Millisecond)
				continue
			}
			if !from.IP.Equal(peerUDP.IP) {
				if *verbose {
					log.Printf("ignored tunnel pkt from unexpected IP %s (expect %s)", from.IP, peerUDP.IP)
				}
				continue
			}
			pkt := append([]byte(nil), buf[:n]...)

			if *mode == "source" {
				// Received query from client side -> send to Apple TV (unicast) and multicast on br-lan.
				var dstUnicast syscall.SockaddrInet4
				dstUnicast.Port = 5353
				copy(dstUnicast.Addr[:], targetIP.To4())
				if err := syscall.Sendto(mdnsFD, pkt, 0, &dstUnicast); err != nil && *verbose {
					log.Printf("unicast query to %s err: %v", targetIP, err)
				}
				if err := syscall.Sendto(mdnsFD, pkt, 0, mdnsDst); err != nil && *verbose {
					log.Printf("multicast query err: %v", err)
				}
				if *verbose {
					log.Printf("tunnel->LAN query (%d bytes) -> %s", len(pkt), targetIP)
				}
			} else {
				// Client mode: received sanitized Apple TV response -> inject to br-lan multicast.
				if err := syscall.Sendto(mdnsFD, pkt, 0, mdnsDst); err != nil {
					log.Printf("inject mDNS response err: %v", err)
				}
				if msg, err := parseDNSMessage(pkt); err == nil && len(msg.Answers) > 0 {
					key := fmt.Sprintf("%s:%d", strings.ToLower(msg.Answers[0].Name), msg.Answers[0].Type)
					cacheMu.Lock()
					respCache[key] = cacheEntry{data: pkt, ts: time.Now()}
					cacheMu.Unlock()
					if *verbose {
						log.Printf("tunnel->LAN response injected (%d bytes): %s(t=%d) an=%d ar=%d",
							len(pkt), msg.Answers[0].Name, msg.Answers[0].Type, len(msg.Answers), len(msg.Additionals))
					}
				} else if *verbose {
					log.Printf("tunnel->LAN response injected (%d bytes)", len(pkt))
				}
			}
		}
	}()

	// Source mode: initial probe + periodic refresh every 60s so client cache stays warm.
	if *mode == "source" {
		probe := buildProbeQuery([]dnsQuestion{
			{Name: "_airplay._tcp.local", Type: dnsTypePTR, Class: 1},
			{Name: "_raop._tcp.local", Type: dnsTypePTR, Class: 1},
			{Name: "_companion-link._tcp.local", Type: dnsTypePTR, Class: 1},
			{Name: "_mediaremotetv._tcp.local", Type: dnsTypePTR, Class: 1},
		})
		go func() {
			time.Sleep(1 * time.Second)
			var dstUnicast syscall.SockaddrInet4
			dstUnicast.Port = 5353
			copy(dstUnicast.Addr[:], targetIP.To4())
			for {
				if err := syscall.Sendto(mdnsFD, probe, 0, &dstUnicast); err != nil && *verbose {
					log.Printf("probe to %s err: %v", targetIP, err)
				} else if *verbose {
					log.Printf("sent proactive mDNS probe (%d bytes) -> %s", len(probe), targetIP)
				}
				time.Sleep(60 * time.Second)
			}
		}()
	}

	// Main loop: read LAN mDNS packets on UDP 5353.
	buf := make([]byte, 9000)
	var lastQuerySent time.Time
	var lastQueryKey string
	var lastCacheReplay time.Time

	for {
		n, from, err := syscall.Recvfrom(mdnsFD, buf, 0)
		if err != nil {
			log.Printf("mdns recv err: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		sa4, ok := from.(*syscall.SockaddrInet4)
		if !ok {
			continue
		}
		srcIP := net.IP(sa4.Addr[:])
		if srcIP.Equal(ifaceIP) || !ifaceNet.Contains(srcIP) {
			continue
		}
		raw := buf[:n]

		if *mode == "source" {
			if !srcIP.Equal(targetIP) {
				continue
			}
			clean, desc, ok := sanitizeATVResponse(raw, targetIP)
			if !ok {
				continue
			}
			if _, err := tunnelConn.WriteToUDP(clean, peerUDP); err != nil {
				log.Printf("send to peer err: %v", err)
			} else if *verbose {
				log.Printf("ATV(%s)->tunnel (%d->%d bytes): %s", srcIP, len(raw), len(clean), desc)
			}
		} else {
			qPkt, desc, ok := matchQueryServices(raw, patterns)
			if !ok {
				continue
			}
			now := time.Now()
			if desc == lastQueryKey && now.Sub(lastQuerySent) < 300*time.Millisecond {
				continue
			}
			lastQueryKey = desc
			lastQuerySent = now

			// Replay warm cached responses (throttled to 500ms) for instant discovery.
			if now.Sub(lastCacheReplay) >= 500*time.Millisecond {
				lastCacheReplay = now
				cacheMu.Lock()
				for k, ent := range respCache {
					if now.Sub(ent.ts) > 3*time.Minute {
						delete(respCache, k)
						continue
					}
					_ = syscall.Sendto(mdnsFD, ent.data, 0, mdnsDst)
				}
				cacheMu.Unlock()
			}

			if _, err := tunnelConn.WriteToUDP(qPkt, peerUDP); err != nil {
				log.Printf("send query to peer err: %v", err)
			} else if *verbose {
				log.Printf("LAN(%s)->tunnel query (%d bytes): %s", srcIP, len(qPkt), desc)
			}
		}
	}
}
