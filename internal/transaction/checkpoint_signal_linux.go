package transaction

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func terminateCheckpointBySignal(sig syscall.Signal) {
	runtime.LockOSThread()
	const linuxSignalSetSize = 8
	const linuxSignalUnblock = 1
	var defaultAction [4]uint64
	mask := uint64(1) << (sig - 1)
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(sig), uintptr(unsafe.Pointer(&defaultAction)), 0, linuxSignalSetSize, 0, 0); errno == 0 {
		if _, _, errno := syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, linuxSignalUnblock, uintptr(unsafe.Pointer(&mask)), 0, linuxSignalSetSize, 0, 0); errno == 0 {
			_ = syscall.Tgkill(os.Getpid(), syscall.Gettid(), sig)
		}
	}
	os.Exit(128 + int(sig))
}
