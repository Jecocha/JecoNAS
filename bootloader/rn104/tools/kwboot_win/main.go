// Native Windows kwboot sender for Marvell Armada 370 (NETGEAR ReadyNAS RN104)
// Zero external dependencies; uses Win32 kernel32.dll serial APIs directly.
//
// Usage:
//   kwboot_win.exe --verify <path-to-uart.kwb>
//   kwboot_win.exe COM3 <path-to-uart.kwb>
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	soh = 0x01
	eot = 0x04
	ack = 0x06
	nak = 0x15
	can = 0x18

	xmBlkSz = 128

	genericRead  = 0x80000000
	genericWrite = 0x40000000
	openExisting = 3

	purgeTxAbort = 0x0001
	purgeRxAbort = 0x0002
	purgeTxClear = 0x0004
	purgeRxClear = 0x0008
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procGetCommState    = kernel32.NewProc("GetCommState")
	procSetCommState    = kernel32.NewProc("SetCommState")
	procSetCommTimeouts = kernel32.NewProc("SetCommTimeouts")
	procPurgeComm       = kernel32.NewProc("PurgeComm")
	procSetupComm       = kernel32.NewProc("SetupComm")

	bootMsg = []byte{0xbb, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}
)

type dcb struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   byte
	Parity     byte
	StopBits   byte
	XonChar    byte
	XoffChar   byte
	ErrorChar  byte
	EofChar    byte
	EvtChar    byte
	wReserved1 uint16
}

type commTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

type kwbInfo struct {
	blockID    byte
	flags      byte
	version    byte
	hdrSz      uint32
	srcAddr    uint32
	blockSize  uint32
	destAddr   uint32
	execAddr   uint32
	hdrCsum    byte
	dataCsum   uint32
}

func parseAndVerifyKWB(img []byte) (kwbInfo, error) {
	var info kwbInfo
	if len(img) < 32 {
		return info, fmt.Errorf("image too small (%d bytes)", len(img))
	}
	info.blockID = img[0]
	info.flags = img[1]
	info.blockSize = binary.LittleEndian.Uint32(img[4:8])
	info.version = img[8]
	info.hdrSz = (uint32(img[9]) << 16) | uint32(binary.LittleEndian.Uint16(img[10:12]))
	info.srcAddr = binary.LittleEndian.Uint32(img[12:16])
	info.destAddr = binary.LittleEndian.Uint32(img[16:20])
	info.execAddr = binary.LittleEndian.Uint32(img[20:24])
	info.hdrCsum = img[31]

	if info.blockID != 0x69 {
		return info, fmt.Errorf("invalid blockid 0x%02x (expected 0x69 for UART boot)", info.blockID)
	}
	if info.version != 1 {
		return info, fmt.Errorf("unsupported kwbimage version %d (expected 1)", info.version)
	}
	if info.hdrSz < 32 {
		return info, fmt.Errorf("invalid header size %d", info.hdrSz)
	}
	if info.hdrSz != info.srcAddr {
		return info, fmt.Errorf("hdrsz (%d / 0x%x) != srcaddr (%d / 0x%x)", info.hdrSz, info.hdrSz, info.srcAddr, info.srcAddr)
	}
	if info.hdrSz%xmBlkSz != 0 {
		return info, fmt.Errorf("hdrsz (%d / 0x%x) is not a multiple of %d", info.hdrSz, info.hdrSz, xmBlkSz)
	}
	if uint64(info.srcAddr)+uint64(info.blockSize) > uint64(len(img)) {
		return info, fmt.Errorf("truncated image: need %d bytes, have %d", uint64(info.srcAddr)+uint64(info.blockSize), len(img))
	}
	if info.blockSize < 4 || info.blockSize%4 != 0 {
		return info, fmt.Errorf("invalid blocksize %d (must be >= 4 and multiple of 4)", info.blockSize)
	}

	// Verify 8-bit header checksum over the entire header excluding byte 31 (main_hdr_v1.checksum)
	var sum8 byte
	for i := uint32(0); i < info.hdrSz; i++ {
		if i == 31 {
			continue
		}
		sum8 += img[i]
	}
	if sum8 != info.hdrCsum {
		return info, fmt.Errorf("header checksum mismatch: calc 0x%02x != stored 0x%02x", sum8, info.hdrCsum)
	}

	// Verify 32-bit data checksum (little-endian sum of payload words; last 4 bytes hold checksum)
	dataStart := info.srcAddr
	dataEnd := info.srcAddr + info.blockSize - 4
	var sum32 uint32
	for off := dataStart; off < dataEnd; off += 4 {
		sum32 += binary.LittleEndian.Uint32(img[off : off+4])
	}
	stored32 := binary.LittleEndian.Uint32(img[dataEnd : dataEnd+4])
	info.dataCsum = stored32
	if sum32 != stored32 {
		return info, fmt.Errorf("data checksum mismatch: calc 0x%08x != stored 0x%08x", sum32, stored32)
	}

	return info, nil
}

func openSerial(port string, baud uint32) (syscall.Handle, error) {
	dev := port
	if !strings.HasPrefix(dev, `\\.\`) {
		dev = `\\.\` + dev
	}
	p, err := syscall.UTF16PtrFromString(dev)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	h, err := syscall.CreateFile(p, genericRead|genericWrite, 0, nil, openExisting, 0, 0)
	if err != nil {
		return syscall.InvalidHandle, fmt.Errorf("open %s: %w", port, err)
	}

	procSetupComm.Call(uintptr(h), 65536, 65536)

	var d dcb
	d.DCBlength = uint32(unsafe.Sizeof(d))
	r, _, callErr := procGetCommState.Call(uintptr(h), uintptr(unsafe.Pointer(&d)))
	if r == 0 {
		syscall.CloseHandle(h)
		return syscall.InvalidHandle, fmt.Errorf("GetCommState: %w", callErr)
	}
	d.BaudRate = baud
	d.ByteSize = 8
	d.Parity = 0   // NOPARITY
	d.StopBits = 0 // ONESTOPBIT
	d.Flags = 0x0001 // fBinary=1, all flow control off
	r, _, callErr = procSetCommState.Call(uintptr(h), uintptr(unsafe.Pointer(&d)))
	if r == 0 {
		syscall.CloseHandle(h)
		return syscall.InvalidHandle, fmt.Errorf("SetCommState: %w", callErr)
	}

	to := commTimeouts{
		ReadIntervalTimeout:         20,
		ReadTotalTimeoutMultiplier:  0,
		ReadTotalTimeoutConstant:    50,
		WriteTotalTimeoutMultiplier: 0,
		WriteTotalTimeoutConstant:   5000,
	}
	r, _, callErr = procSetCommTimeouts.Call(uintptr(h), uintptr(unsafe.Pointer(&to)))
	if r == 0 {
		syscall.CloseHandle(h)
		return syscall.InvalidHandle, fmt.Errorf("SetCommTimeouts: %w", callErr)
	}

	procPurgeComm.Call(uintptr(h), purgeTxAbort|purgeRxAbort|purgeTxClear|purgeRxClear)
	return h, nil
}

func writeAll(h syscall.Handle, data []byte) error {
	for len(data) > 0 {
		var n uint32
		if err := syscall.WriteFile(h, data, &n, nil); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func readSome(h syscall.Handle, buf []byte) (int, error) {
	var n uint32
	if err := syscall.ReadFile(h, buf, &n, nil); err != nil {
		return 0, err
	}
	return int(n), nil
}

func makeXMBlock(seq byte, src []byte) ([]byte, int) {
	pkt := make([]byte, 3+xmBlkSz+1)
	pkt[0] = soh
	pkt[1] = seq
	pkt[2] = ^seq
	n := len(src)
	if n > xmBlkSz {
		n = xmBlkSz
	}
	copy(pkt[3:3+n], src[:n])
	var sum byte
	for i := 0; i < xmBlkSz; i++ {
		sum += pkt[3+i]
	}
	pkt[3+xmBlkSz] = sum
	return pkt, n
}

func setReadTimeout(h syscall.Handle, intervalMs, constMs uint32) error {
	to := commTimeouts{
		ReadIntervalTimeout:         intervalMs,
		ReadTotalTimeoutMultiplier:  0,
		ReadTotalTimeoutConstant:    constMs,
		WriteTotalTimeoutMultiplier: 0,
		WriteTotalTimeoutConstant:   5000,
	}
	r, _, callErr := procSetCommTimeouts.Call(uintptr(h), uintptr(unsafe.Pointer(&to)))
	if r == 0 {
		return fmt.Errorf("SetCommTimeouts: %w", callErr)
	}
	return nil
}

func sendBootMagic(h syscall.Handle) error {
	fmt.Println("Waiting for RN104 BootROM (power on the NAS now)...")
	// Win32 instant non-blocking read: single-threaded loop avoids synchronous handle contention
	if err := setReadTimeout(h, 0xFFFFFFFF, 0); err != nil {
		return err
	}
	defer setReadTimeout(h, 20, 50)

	buf := make([]byte, 256)
	ticker := 0
	sawText := false
	for {
		if err := writeAll(h, bootMsg); err != nil {
			return err
		}
		time.Sleep(5 * time.Millisecond)

		n, err := readSome(h, buf)
		if err != nil {
			return err
		}
		if n > 0 {
			if bytes.IndexByte(buf[:n], nak) >= 0 {
				fmt.Println("\nBootROM responded with NAK! Draining line before XMODEM...")
				time.Sleep(100 * time.Millisecond)
				procPurgeComm.Call(uintptr(h), purgeRxClear)
				freshDeadline := time.Now().Add(2 * time.Second)
				gotFresh := false
				for time.Now().Before(freshDeadline) {
					rn, rerr := readSome(h, buf)
					if rerr != nil {
						return rerr
					}
					if rn > 0 && bytes.IndexByte(buf[:rn], nak) >= 0 {
						gotFresh = true
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				if gotFresh {
					fmt.Println("Fresh NAK received. Starting XMODEM transfer...")
				} else {
					fmt.Println("No extra NAK within 2s. Starting XMODEM transfer...")
				}
				return nil
			}
			for _, b := range buf[:n] {
				if b == '\r' || b == '\n' || b == '\t' || (b >= 0x20 && b < 0x7f) {
					if !sawText {
						fmt.Println()
						sawText = true
					}
					os.Stdout.Write([]byte{b})
				}
			}
		}
		ticker++
		if !sawText && ticker%200 == 0 {
			fmt.Print(".")
		}
	}
}

func sendXMStream(h syscall.Handle, seq *byte, data []byte, isHeader bool) error {
	total := len(data)
	sent := 0
	lastPct := -1
	label := "data"
	if isHeader {
		label = "header"
	}
	fmt.Printf("Sending boot image %s (%d bytes)...\n", label, total)

	rbuf := make([]byte, 256)
	for sent < total {
		chunk := data[sent:]
		pkt, n := makeXMBlock(*seq, chunk)
		isLastHeader := isHeader && (sent+n >= total)

		maxRetries := 1
		if isHeader && !isLastHeader {
			maxRetries = 64
		}
		accepted := false
		lastReason := "no response (timeout)"
		for attempt := 0; attempt < maxRetries; attempt++ {
			if err := writeAll(h, pkt); err != nil {
				return err
			}
			timeout := 5 * time.Second
			if isHeader && !isLastHeader {
				timeout = 2 * time.Second
			} else if isLastHeader {
				timeout = 15 * time.Second
			}
			deadline := time.Now().Add(timeout)
			sawText := false
			for time.Now().Before(deadline) {
				rn, err := readSome(h, rbuf)
				if err != nil {
					return err
				}
				if rn == 0 {
					continue
				}
				for i := 0; i < rn; i++ {
					b := rbuf[i]
					if b == ack {
						accepted = true
						break
					}
					if b == nak && !sawText {
						if isHeader && !isLastHeader {
							lastReason = fmt.Sprintf("NAK on attempt %d/%d", attempt+1, maxRetries)
							time.Sleep(50 * time.Millisecond)
							procPurgeComm.Call(uintptr(h), purgeRxClear)
							goto retryPkt
						}
						return fmt.Errorf("%s packet %d rejected with NAK", label, *seq)
					}
					if b == can {
						return fmt.Errorf("%s transfer cancelled by BootROM (CAN)", label)
					}
					if isLastHeader {
						if b == '\r' || b == '\n' || b == '\t' || (b >= 0x20 && b < 0x7f) {
							sawText = true
							os.Stdout.Write([]byte{b})
						}
					} else {
						lastReason = fmt.Sprintf("unexpected byte 0x%02x on attempt %d/%d", b, attempt+1, maxRetries)
						return fmt.Errorf("unexpected byte 0x%02x during %s packet %d", b, label, *seq)
					}
				}
				if accepted {
					break
				}
			}
			if accepted {
				break
			}
			lastReason = fmt.Sprintf("timeout waiting for ACK (attempt %d/%d)", attempt+1, maxRetries)
		retryPkt:
		}
		if !accepted {
			return fmt.Errorf("failed on %s packet %d after %d attempts: %s", label, *seq, maxRetries, lastReason)
		}

		*seq++
		sent += n
		pct := (sent * 100) / total
		if pct >= lastPct+5 || sent == total {
			fmt.Printf("\r  %s: %3d%% (%d/%d bytes)", label, pct, sent, total)
			lastPct = pct
		}
	}
	fmt.Println()
	return nil
}

func sendEOT(h syscall.Handle) error {
	buf := make([]byte, 64)
	for i := 0; i < 16; i++ {
		if err := writeAll(h, []byte{eot}); err != nil {
			return err
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			n, err := readSome(h, buf)
			if err != nil {
				return err
			}
			for j := 0; j < n; j++ {
				if buf[j] == ack {
					return nil
				}
				if buf[j] == nak {
					goto nextTry
				}
			}
		}
	nextTry:
	}
	return errors.New("timeout waiting for ACK after EOT")
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "Usage:\n  %s --verify <uart.kwb>\n  %s <COMx> <uart.kwb>\n", os.Args[0], os.Args[0])
		os.Exit(2)
	}
	modeOrPort := os.Args[1]
	kwbPath := os.Args[2]

	img, err := os.ReadFile(kwbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR reading %s: %v\n", kwbPath, err)
		os.Exit(1)
	}

	info, err := parseAndVerifyKWB(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "INVALID KWB: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("KWB OK: %s (%d bytes)\n", kwbPath, len(img))
	fmt.Printf("  blockid=0x%02x (UART)  flags=0x%02x  ver=%d\n", info.blockID, info.flags, info.version)
	fmt.Printf("  hdrsz=0x%x (%d)  srcaddr=0x%x  blocksize=0x%x (%d)\n", info.hdrSz, info.hdrSz, info.srcAddr, info.blockSize, info.blockSize)
	fmt.Printf("  dest=0x%08x  exec=0x%08x  hdr_csum8=0x%02x  data_csum32=0x%08x\n", info.destAddr, info.execAddr, info.hdrCsum, info.dataCsum)

	if modeOrPort == "--verify" {
		fmt.Println("Dry-run verify PASSED.")
		return
	}

	h, err := openSerial(modeOrPort, 115200)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
	defer syscall.CloseHandle(h)

	if err := sendBootMagic(h); err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR in boot handshake: %v\n", err)
		os.Exit(1)
	}

	seq := byte(1)
	hdrBytes := img[:info.hdrSz]
	dataBytes := img[info.srcAddr : info.srcAddr+info.blockSize]

	if err := sendXMStream(h, &seq, hdrBytes, true); err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR sending header: %v\n", err)
		os.Exit(1)
	}
	if err := sendXMStream(h, &seq, dataBytes, false); err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR sending data: %v\n", err)
		os.Exit(1)
	}
	if err := sendEOT(h); err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR finishing transfer: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("\n=== Transfer complete! Streaming serial console (Ctrl+C to exit) ===")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)

	done := make(chan struct{})
	go func() {
		defer close(done)
		in := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(in)
			if n > 0 {
				if werr := writeAll(h, in[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	rbuf := make([]byte, 1024)
	for {
		select {
		case <-sigCh:
			fmt.Println("\nExiting kwboot_win.")
			return
		default:
			n, err := readSome(h, rbuf)
			if n > 0 {
				os.Stdout.Write(rbuf[:n])
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "\nSerial read error: %v\n", err)
				return
			}
		}
	}
}
