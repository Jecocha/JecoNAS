package main

import (
	"encoding/json"
	"testing"
)

func TestV211FreeDevicesFiltersBiosgrubAndESP(t *testing.T) {
	all := []lsblkDev{
		{
			Name: "sda",
			Type: "disk",
			Size: json.Number("21474836480"),
			Children: []lsblkDev{
				{Name: "sda1", Type: "part", Size: json.Number("1048576"), Parttype: "21686148-6449-6e6f-744e-656564454649"},
				{Name: "sda2", Type: "part", Size: json.Number("21473787904"), Fstype: "linux_raid_member", Children: []lsblkDev{
					{Name: "md0", Type: "raid1", Size: json.Number("21472000000"), Fstype: "ext4", Mountpoint: "/"},
				}},
			},
		},
		{
			Name: "sdb",
			Type: "disk",
			Size: json.Number("21474836480"),
			Children: []lsblkDev{
				// Tiny partition on a system disk with empty parttype must also be hidden.
				{Name: "sdb1", Type: "part", Size: json.Number("1048576"), Parttype: ""},
				{Name: "sdb2", Type: "part", Size: json.Number("536870912"), Parttype: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"},
				{Name: "sdb3", Type: "part", Size: json.Number("20936916992"), Fstype: "linux_raid_member", Children: []lsblkDev{
					{Name: "md0", Type: "raid1", Size: json.Number("20935000000"), Fstype: "ext4", Mountpoint: "/"},
				}},
			},
		},
		{
			Name: "nvme0n1",
			Type: "disk",
			Size: json.Number("21474836480"),
			Children: []lsblkDev{
				{Name: "nvme0n1p1", Type: "part", Size: json.Number("536870912"), Parttype: "0xef"},
				{Name: "nvme0n1p2", Type: "part", Size: json.Number("20937965568"), Fstype: "ext4", Mountpoint: "/"},
			},
		},
		{
			Name: "sdc",
			Type: "disk",
			Size: json.Number("32212254720"),
		},
	}

	got := freeDevicesFrom(all)
	if len(got) != 1 || got[0]["name"] != "sdc" {
		t.Fatalf("expected only sdc free, got %#v", got)
	}
}

func TestV211VolumesFiltersSecondaryESPAndDedupsMD(t *testing.T) {
	prevMock := mock
	mock = false
	t.Cleanup(func() { mock = prevMock })

	mdChild := lsblkDev{
		Name:       "md127",
		Type:       "raid1",
		Size:       json.Number("6609108992"),
		Fstype:     "btrfs",
		UUID:       "11111111-2222-3333-4444-555555555555",
		Mountpoint: "/datam3",
	}
	all := []lsblkDev{
		{
			Name: "sda",
			Type: "disk",
			Children: []lsblkDev{
				{Name: "sda1", Type: "part", Size: json.Number("510656512"), Fstype: "vfat", Parttype: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b", Mountpoint: "/boot/efi"},
				{Name: "sda4", Type: "part", Size: json.Number("6609108992"), Fstype: "linux_raid_member", Children: []lsblkDev{mdChild}},
			},
		},
		{
			Name: "sdb",
			Type: "disk",
			Children: []lsblkDev{
				{Name: "sdb1", Type: "part", Size: json.Number("510656512"), Fstype: "vfat", Parttype: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b", Label: ""},
				{Name: "sdb4", Type: "part", Size: json.Number("6609108992"), Fstype: "linux_raid_member", Children: []lsblkDev{mdChild}},
			},
		},
		{
			Name: "sdc",
			Type: "disk",
			Children: []lsblkDev{
				{Name: "sdc1", Type: "part", Size: json.Number("510656512"), Fstype: "vfat", Label: "EFI2"},
				{Name: "sdc4", Type: "part", Size: json.Number("6609108992"), Fstype: "linux_raid_member", Children: []lsblkDev{mdChild}},
			},
		},
		{
			// JBOD Btrfs multi-disk: distinct member devices sharing UUID MUST be preserved.
			Name:       "sdd",
			Type:       "disk",
			Size:       json.Number("10737418240"),
			Fstype:     "btrfs",
			UUID:       "22222222-3333-4444-5555-666666666666",
			Mountpoint: "/jbod",
		},
		{
			Name:   "sde",
			Type:   "disk",
			Size:   json.Number("10737418240"),
			Fstype: "btrfs",
			UUID:   "22222222-3333-4444-5555-666666666666",
		},
	}

	got := volumesFrom(all)
	if len(got) != 2 {
		t.Fatalf("expected 2 data volumes (/datam3 and /jbod), got %d: %#v", len(got), got)
	}
	if got[0].Mount != "/datam3" || len(got[0].Devices) != 1 || got[0].Devices[0] != "/dev/md127" {
		t.Fatalf("expected single deduplicated /dev/md127 on /datam3, got mount=%q devices=%#v", got[0].Mount, got[0].Devices)
	}
	if got[1].Mount != "/jbod" || len(got[1].Devices) != 2 {
		t.Fatalf("expected 2 distinct JBOD members on /jbod, got mount=%q devices=%#v", got[1].Mount, got[1].Devices)
	}
}

func TestV211SelectOSBootArrayPriority(t *testing.T) {
	if p, deg := selectOSBootArray(nil); p != nil || deg {
		t.Fatalf("expected nil,false on empty arrays, got %#v degraded=%v", p, deg)
	}

	healthy := []MdArray{
		{Name: "md1", Level: "raid1", Status: "[UU]"},
		{Name: "md0", Level: "raid1", Status: "[UU]"},
	}
	p, deg := selectOSBootArray(healthy)
	if p == nil || p.Name != "md0" || deg {
		t.Fatalf("expected healthy md0, got %#v degraded=%v", p, deg)
	}

	degSwap := []MdArray{
		{Name: "md1", Level: "raid1", Status: "[U_]"},
		{Name: "md0", Level: "raid1", Status: "[UU]"},
	}
	p, deg = selectOSBootArray(degSwap)
	if p == nil || p.Name != "md1" || !deg {
		t.Fatalf("expected degraded md1 flagged, got %#v degraded=%v", p, deg)
	}

	bothDeg := []MdArray{
		{Name: "md1", Level: "raid1", Status: "[U_]"},
		{Name: "md0", Level: "raid1", Status: "[U_]"},
	}
	p, deg = selectOSBootArray(bothDeg)
	if p == nil || p.Name != "md0" || !deg {
		t.Fatalf("expected degraded md0 preferred over degraded md1, got %#v degraded=%v", p, deg)
	}
}
