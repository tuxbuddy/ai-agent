//go:build linux && !amd64 && !arm64 && !s390x

package sandbox

import "golang.org/x/sys/unix"

// legacyBaseSyscalls / legacyFileOpsSyscalls / legacyProcSyscalls：
// 其余架构（riscv64/loong64 等）与 arm64 同理，只保留现代系统调用表。
var (
	legacyBaseSyscalls    = []uint32{}
	legacyFileOpsSyscalls = []uint32{}
	legacyProcSyscalls    = []uint32{}
)

// scSemop：SysV semop（通用表直接有）。
const scSemop = unix.SYS_SEMOP
