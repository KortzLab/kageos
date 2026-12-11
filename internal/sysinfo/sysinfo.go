// Package sysinfo collects system metrics: CPU, memory, disks, network,
// load and temperatures.
package sysinfo

import (
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
)

// Metrics is one snapshot. Rates are averages since the previous snapshot.
type Metrics struct {
	Time         time.Time     `json:"time"`
	CPU          CPU           `json:"cpu"`
	Memory       Memory        `json:"memory"`
	Swap         Swap          `json:"swap"`
	Load         [3]float64    `json:"load"`
	Uptime       uint64        `json:"uptime"` // seconds
	Disks        []Disk        `json:"disks"`
	DiskIO       IORate        `json:"disk_io"`
	Network      []Interface   `json:"network"`
	Temperatures []Temperature `json:"temperatures"`
}

// CPU is the busy share of all cores and of each core, in percent.
type CPU struct {
	Percent float64   `json:"percent"`
	Cores   []float64 `json:"cores"`
}

// Memory is in bytes. Used excludes caches the kernel can reclaim.
type Memory struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
}

// Swap is in bytes.
type Swap struct {
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

// Disk is the usage of one mounted filesystem, in bytes.
type Disk struct {
	Mount      string `json:"mount"`
	Device     string `json:"device"`
	Filesystem string `json:"filesystem"`
	Total      uint64 `json:"total"`
	Used       uint64 `json:"used"`
}

// IORate is bytes per second.
type IORate struct {
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

// Interface is the throughput of one network interface, in bytes per second.
type Interface struct {
	Name string  `json:"name"`
	Rx   float64 `json:"rx"`
	Tx   float64 `json:"tx"`
}

// Temperature is one sensor reading in degrees Celsius.
type Temperature struct {
	Sensor  string  `json:"sensor"`
	Celsius float64 `json:"celsius"`
}

// cpuBusy returns the busy share between two CPU time samples, in percent.
// Guest time is already counted in user time, so it is not added again.
func cpuBusy(prev, cur cpu.TimesStat) float64 {
	idle := func(t cpu.TimesStat) float64 { return t.Idle + t.Iowait }
	total := func(t cpu.TimesStat) float64 {
		return t.User + t.Nice + t.System + t.Idle + t.Iowait + t.Irq + t.Softirq + t.Steal
	}
	dTotal := total(cur) - total(prev)
	if dTotal <= 0 {
		return 0
	}
	busy := (dTotal - (idle(cur) - idle(prev))) / dTotal * 100
	return min(max(busy, 0), 100)
}

// rate returns the per-second change of a counter. A counter that went
// backwards was reset, for example when an interface came back up, and
// gives no rate for that interval.
func rate(prev, cur uint64, seconds float64) float64 {
	if cur < prev || seconds <= 0 {
		return 0
	}
	return float64(cur-prev) / seconds
}
