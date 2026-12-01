package sysinfo

import (
	"context"
	"testing"
)

func TestCollectorCollect(t *testing.T) {
	c := NewCollector()
	stats := c.Collect(context.Background(), []MountPath{
		{Name: "data", Path: t.TempDir()},
	})
	if stats.CPUCores <= 0 {
		t.Fatalf("expected positive CPUCores, got %d", stats.CPUCores)
	}
	if stats.MemTotal == 0 {
		t.Fatalf("expected non-zero MemTotal")
	}
	if len(stats.Disks) != 1 || stats.Disks[0].TotalBytes == 0 {
		t.Fatalf("expected 1 disk stat with total bytes, got %+v", stats.Disks)
	}
	if stats.NetRxBps < 0 || stats.NetTxBps < 0 {
		t.Fatalf("expected non-negative network rates, got rx=%.2f tx=%.2f", stats.NetRxBps, stats.NetTxBps)
	}
	if !isLoopbackNIC("lo") || !isLoopbackNIC("lo0") || isLoopbackNIC("eth0") || isLoopbackNIC("en0") {
		t.Fatalf("unexpected loopback detection result")
	}
}
