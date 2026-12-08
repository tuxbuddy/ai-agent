//go:build linux && s390x

package sandbox

// s390x 的 x/sys/unix 未定义 SYS_SEMOP；SysV 信号量在该架构的 seccomp
// allowlist 中 fail-closed（哨兵值不会命中任何真实调用号）。
// 其余与 arm64 同理：只保留现代系统调用表。
var (
	legacyBaseSyscalls    = []uint32{}
	legacyFileOpsSyscalls = []uint32{}
	legacyProcSyscalls    = []uint32{}
)

const scSemop = 0xffffff
