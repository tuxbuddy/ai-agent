//go:build linux && arm64

package sandbox

import "golang.org/x/sys/unix"

// legacyBaseSyscalls：arm64 无 legacy 系统调用表，全部走现代等价物
// （openat/pipe2/ppoll/pselect6/getpgrp/dup3/epoll_pwait/utimensat/clone…）。
var legacyBaseSyscalls = []uint32{}

// legacyFileOpsSyscalls：arm64 走 *at 现代集。
var legacyFileOpsSyscalls = []uint32{}

// legacyProcSyscalls：arm64 用 clone/clone3。
var legacyProcSyscalls = []uint32{}

// scSemop：SysV semop。
const scSemop = unix.SYS_SEMOP
