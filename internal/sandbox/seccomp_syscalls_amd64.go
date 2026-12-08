//go:build linux && amd64

package sandbox

import "golang.org/x/sys/unix"

// legacyBaseSyscalls 是仅 amd64 存在的 legacy 系统调用号（arm64 内核没有
// legacy 表，x/sys/unix 不定义这些常量）。现代等价物（openat/pipe2/ppoll/
// pselect6/getpgrp/dup3/epoll_pwait/utimensat/clone…）已在通用集。
var legacyBaseSyscalls = []uint32{
	// ── I/O / fs ──
	unix.SYS_ACCESS, unix.SYS_PIPE,
	unix.SYS_SELECT, unix.SYS_POLL,
	unix.SYS_OPEN, unix.SYS_STAT, unix.SYS_LSTAT,
	unix.SYS_READLINK, unix.SYS_GETDENTS,
	// ── process / misc ──
	unix.SYS_GETPGRP, unix.SYS_DUP2, unix.SYS_ARCH_PRCTL,
	unix.SYS_EPOLL_WAIT, unix.SYS_FUTIMESAT,
	unix.SYS_ALARM,
}

// legacyFileOpsSyscalls：文件创建/删除 policy 的 legacy 名
// （现代等价物 mkdirat/unlinkat/symlinkat/linkat/renameat/fchmodat/fchownat/mknodat）。
var legacyFileOpsSyscalls = []uint32{
	unix.SYS_CREAT, unix.SYS_MKDIR, unix.SYS_UNLINK,
	unix.SYS_RMDIR, unix.SYS_SYMLINK, unix.SYS_LINK,
	unix.SYS_RENAME, unix.SYS_RENAMEAT, unix.SYS_CHMOD,
	unix.SYS_CHOWN, unix.SYS_MKNOD,
}

// legacyProcSyscalls：进程管理 policy 的 legacy 名（fork → clone）。
var legacyProcSyscalls = []uint32{
	unix.SYS_FORK, unix.SYS_VFORK,
}

// scSemop：SysV semop。
const scSemop = unix.SYS_SEMOP
