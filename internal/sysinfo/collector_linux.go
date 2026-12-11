package sysinfo

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/sensors"
)

// sample holds the counters that rates are computed from.
type sample struct {
	at      time.Time
	cpu     cpu.TimesStat
	cores   []cpu.TimesStat
	diskIO  map[string]disk.IOCountersStat
	network []net.IOCountersStat
}

// Collector produces Metrics. Rates need two samples, so the first call
// after creating it reports them as zero.
type Collector struct {
	prev *sample
}

// Collect reads the current metrics.
func (c *Collector) Collect(ctx context.Context) (Metrics, error) {
	cur, err := takeSample(ctx)
	if err != nil {
		return Metrics{}, err
	}
	m := Metrics{Time: cur.at}
	if prev := c.prev; prev != nil {
		secs := cur.at.Sub(prev.at).Seconds()
		m.CPU.Percent = cpuBusy(prev.cpu, cur.cpu)
		for i := range min(len(prev.cores), len(cur.cores)) {
			m.CPU.Cores = append(m.CPU.Cores, cpuBusy(prev.cores[i], cur.cores[i]))
		}
		m.DiskIO = diskRate(prev.diskIO, cur.diskIO, secs)
		m.Network = networkRates(prev.network, cur.network, secs)
	}
	c.prev = cur

	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return Metrics{}, err
	}
	m.Memory = Memory{Total: vm.Total, Used: vm.Total - vm.Available, Available: vm.Available}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		m.Swap = Swap{Total: sw.Total, Used: sw.Used}
	}
	if avg, err := load.AvgWithContext(ctx); err == nil {
		m.Load = [3]float64{avg.Load1, avg.Load5, avg.Load15}
	}
	if up, err := host.UptimeWithContext(ctx); err == nil {
		m.Uptime = up
	}
	m.Disks = filesystems(ctx)
	m.Temperatures = temperatures(ctx)
	return m, nil
}

func takeSample(ctx context.Context) (*sample, error) {
	total, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(total) == 0 {
		return nil, err
	}
	cores, err := cpu.TimesWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	s := &sample{at: time.Now(), cpu: total[0], cores: cores}
	// Disk and network counters are optional: some containers hide them.
	s.diskIO, _ = disk.IOCountersWithContext(ctx)
	s.network, _ = net.IOCountersWithContext(ctx, true)
	return s, nil
}

// diskRate sums throughput over whole disks only. Partitions, device-mapper
// and RAID devices would count the same bytes again, and loop and RAM
// devices are not storage.
func diskRate(prev, cur map[string]disk.IOCountersStat, secs float64) IORate {
	var r IORate
	for name, c := range cur {
		p, ok := prev[name]
		if !ok || !wholeDisk(name) {
			continue
		}
		r.Read += rate(p.ReadBytes, c.ReadBytes, secs)
		r.Write += rate(p.WriteBytes, c.WriteBytes, secs)
	}
	return r
}

var skippedDisks = regexp.MustCompile(`^(loop|ram|zram|dm-|md|sr|fd)`)

func wholeDisk(name string) bool {
	if skippedDisks.MatchString(name) {
		return false
	}
	_, err := os.Stat("/sys/block/" + name)
	return err == nil
}

// networkRates lists interfaces other than loopback and the virtual ends of
// container networks, which mirror traffic already counted elsewhere.
func networkRates(prev, cur []net.IOCountersStat, secs float64) []Interface {
	before := make(map[string]net.IOCountersStat, len(prev))
	for _, p := range prev {
		before[p.Name] = p
	}
	var out []Interface
	for _, c := range cur {
		p, ok := before[c.Name]
		if !ok || c.Name == "lo" || strings.HasPrefix(c.Name, "veth") {
			continue
		}
		out = append(out, Interface{Name: c.Name, Rx: rate(p.BytesRecv, c.BytesRecv, secs), Tx: rate(p.BytesSent, c.BytesSent, secs)})
	}
	slices.SortFunc(out, func(a, b Interface) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Read-only images and memory-backed filesystems are not storage worth
// watching, even when they sit on a block device.
var skippedFilesystems = map[string]bool{"squashfs": true, "tmpfs": true, "devtmpfs": true, "ramfs": true}

// filesystems lists the root filesystem, whatever its type (in a container
// it is an overlay), and filesystems on local block devices. Network
// filesystems are left out on purpose: statfs on an unreachable NFS server
// can block for minutes.
func filesystems(ctx context.Context) []Disk {
	parts, err := disk.PartitionsWithContext(ctx, true)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Disk
	for _, p := range parts {
		local := strings.HasPrefix(p.Device, "/dev/") && !skippedFilesystems[p.Fstype]
		if (!local && p.Mountpoint != "/") || seen[p.Device] || !isDir(p.Mountpoint) {
			continue
		}
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil || u.Total == 0 {
			continue
		}
		// Bind mounts show the same device again.
		seen[p.Device] = true
		out = append(out, Disk{Mount: p.Mountpoint, Device: p.Device, Filesystem: p.Fstype, Total: u.Total, Used: u.Used})
	}
	slices.SortFunc(out, func(a, b Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return out
}

// isDir rules out single files mounted into place, as container runtimes
// do for /etc/hosts and /etc/hostname.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func temperatures(ctx context.Context) []Temperature {
	// Some sensors fail to read while others work; the readings that came
	// back are still useful.
	stats, _ := sensors.TemperaturesWithContext(ctx)
	var out []Temperature
	for _, s := range stats {
		if s.Temperature > 0 {
			out = append(out, Temperature{Sensor: s.SensorKey, Celsius: s.Temperature})
		}
	}
	return out
}
