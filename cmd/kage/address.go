package main

import (
	"net"
	"os"
)

func interfaceAddrs() []net.Addr {
	addrs, _ := net.InterfaceAddrs()
	return addrs
}

// guessAddress picks the address people most likely reach the server on,
// and reports whether it is public. Cloud servers behind NAT only have
// private addresses on their interfaces; finding the public one would mean
// asking an outside service, so the caller says so instead.
//
// Preference: public IPv4, public IPv6, private IPv4, private IPv6, then
// the host name.
func guessAddress(addrs []net.Addr) (string, bool) {
	var best net.IP
	bestRank := 0
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || !ipnet.IP.IsGlobalUnicast() {
			continue
		}
		ip := ipnet.IP
		rank := 1
		if ip.To4() != nil {
			rank++
		}
		if !ip.IsPrivate() {
			rank += 2
		}
		if rank > bestRank {
			best, bestRank = ip, rank
		}
	}
	if best == nil {
		host, _ := os.Hostname()
		return host, false
	}
	return best.String(), !best.IsPrivate()
}
