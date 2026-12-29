//go:build windows

package nxstore

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

const (
	lockfileExclusiveLock  = 0x2
	lockfileFailImmediately = 0x1
	sentinelOffsetHigh     = 0x00100000
	sentinelOffsetLow      = 0x00000001
)

// Windows 字节区间锁对同进程其他句柄也生效，锁真实区间会挡住 SQLite 自己的读写。
// 因此锁一个远超 EOF 的 1 字节哨兵区间：只用于互斥第二个 nxstore.Open。
func lockExclusiveNB(f *os.File) error {
	ol := &syscall.Overlapped{Offset: sentinelOffsetLow, OffsetHigh: sentinelOffsetHigh}
	r1, _, e1 := syscall.SyscallN(procLockFileEx.Addr(), f.Fd(),
		lockfileExclusiveLock|lockfileFailImmediately, 0, 1, 0,
		uintptr(unsafe.Pointer(ol)))
	if r1 == 0 {
		return e1
	}
	return nil
}

func unlockFile(f *os.File) {
	ol := &syscall.Overlapped{Offset: sentinelOffsetLow, OffsetHigh: sentinelOffsetHigh}
	syscall.SyscallN(procUnlockFileEx.Addr(), f.Fd(), 0, 1, 0,
		uintptr(unsafe.Pointer(ol)))
}
