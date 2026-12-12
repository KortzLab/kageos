package main

import (
	"net"
	"os"
	"testing"
)

func addrs(t *testing.T, cidrs ...string) []net.Addr {
	t.Helper()
	var out []net.Addr
	for _, c := range cidrs {
		ip, ipnet, err := net.ParseCIDR(c)
		if err != nil {
			t.Fatal(err)
		}
		ipnet.IP = ip
		out = append(out, ipnet)
	}
	return out
}

func TestGuessAddress(t *testing.T) {
	hostname, _ := os.Hostname()
	tests := []struct {
		name       string
		addrs      []net.Addr
		want       string
		wantPublic bool
	}{
		{"public after private", addrs(t, "127.0.0.1/8", "10.150.0.2/32", "136.90.17.126/32"), "136.90.17.126", true},
		{"public IPv6 over private IPv4", addrs(t, "10.0.0.5/24", "2001:db8::10/64", "fe80::1/64"), "2001:db8::10", true},
		{"public IPv4 over public IPv6", addrs(t, "2001:db8::10/64", "203.0.113.7/24"), "203.0.113.7", true},
		{"only private, as behind cloud NAT", addrs(t, "127.0.0.1/8", "10.150.0.2/32", "172.17.0.1/16"), "10.150.0.2", false},
		{"private IPv4 over private IPv6", addrs(t, "fd00::2/64", "192.168.1.20/24"), "192.168.1.20", false},
		{"nothing usable", addrs(t, "127.0.0.1/8", "::1/128", "fe80::1/64"), hostname, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, public := guessAddress(tt.addrs)
			if got != tt.want || public != tt.wantPublic {
				t.Errorf("guessAddress() = %q, %v; want %q, %v", got, public, tt.want, tt.wantPublic)
			}
		})
	}
}
