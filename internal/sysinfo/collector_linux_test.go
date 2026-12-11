package sysinfo

import (
	"context"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/net"
)

func TestCollect(t *testing.T) {
	var c Collector
	first, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.CPU.Cores != nil {
		t.Error("the first snapshot reports per-core usage without a previous sample")
	}
	time.Sleep(200 * time.Millisecond)
	m, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.CPU.Cores) == 0 || m.CPU.Percent < 0 || m.CPU.Percent > 100 {
		t.Errorf("CPU = %+v", m.CPU)
	}
	if m.Memory.Total == 0 || m.Memory.Used > m.Memory.Total {
		t.Errorf("Memory = %+v", m.Memory)
	}
	if m.Uptime == 0 {
		t.Error("Uptime is zero")
	}
	foundRoot := false
	for _, d := range m.Disks {
		foundRoot = foundRoot || d.Mount == "/"
		if d.Mount == "/etc/hostname" {
			t.Errorf("a file mounted into place is listed as a filesystem: %+v", d)
		}
	}
	if !foundRoot {
		t.Errorf("Disks = %+v, want the root filesystem", m.Disks)
	}
}

func TestNetworkRatesSkipLoopbackAndVirtualEnds(t *testing.T) {
	prev := []net.IOCountersStat{{Name: "lo"}, {Name: "eth0", BytesRecv: 1000, BytesSent: 500}, {Name: "veth1a2b"}}
	cur := []net.IOCountersStat{
		{Name: "lo", BytesRecv: 9999},
		{Name: "eth0", BytesRecv: 3000, BytesSent: 1500},
		{Name: "veth1a2b", BytesRecv: 9999},
		{Name: "wg0", BytesRecv: 5}, // new since the previous sample: no rate yet
	}
	got := networkRates(prev, cur, 2)
	if len(got) != 1 || got[0] != (Interface{Name: "eth0", Rx: 1000, Tx: 500}) {
		t.Errorf("networkRates() = %+v", got)
	}
}
