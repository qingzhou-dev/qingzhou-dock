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
}
