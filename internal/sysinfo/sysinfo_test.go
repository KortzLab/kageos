package sysinfo

import (
	"testing"

	"github.com/shirou/gopsutil/v4/cpu"
)

func TestCPUBusy(t *testing.T) {
	prev := cpu.TimesStat{User: 100, System: 50, Idle: 800, Iowait: 50}
	tests := []struct {
		name string
		cur  cpu.TimesStat
		want float64
	}{
		{"quarter busy", cpu.TimesStat{User: 120, System: 55, Idle: 870, Iowait: 55}, 25},
		{"fully busy", cpu.TimesStat{User: 200, System: 50, Idle: 800, Iowait: 50}, 100},
		{"idle", cpu.TimesStat{User: 100, System: 50, Idle: 900, Iowait: 50}, 0},
		{"no time passed", prev, 0},
		{"counters went back", cpu.TimesStat{User: 10, Idle: 10}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cpuBusy(prev, tt.cur); got != tt.want {
				t.Errorf("cpuBusy() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRate(t *testing.T) {
	tests := []struct {
		prev, cur uint64
		secs      float64
		want      float64
	}{
		{1000, 3000, 2, 1000},
		{1000, 1000, 1, 0},
		{5000, 100, 1, 0}, // reset
		{0, 100, 0, 0},
	}
	for _, tt := range tests {
		if got := rate(tt.prev, tt.cur, tt.secs); got != tt.want {
			t.Errorf("rate(%d, %d, %v) = %v, want %v", tt.prev, tt.cur, tt.secs, got, tt.want)
		}
	}
}
