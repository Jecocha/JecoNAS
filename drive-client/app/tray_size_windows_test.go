//go:build windows

package main

import (
	"testing"
	"unsafe"
)

func TestNotifyIconDataSize(t *testing.T) {
	if sz := unsafe.Sizeof(notifyIconDataW{}); sz != 168 {
		t.Fatalf("NOTIFYICONDATAW_V1_SIZE on amd64 must be 168 bytes, got %d", sz)
	}
}
