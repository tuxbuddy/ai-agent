//go:build linux

package sandbox

import (
	"fmt"
	"runtime"
	"sort"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ApplySeccomp applies seccomp-bpf filter in the current process.
// WARNING: Once applied, restrictions are IRREVERSIBLE.
// This should only be called in the sandbox-apply child process.
func ApplySeccomp(policy *SandboxPolicy) error {
	allowed := buildAllowedSyscalls(policy.AllowedCaps)
	filter := buildSeccompBPF(allowed)

	if len(filter) == 0 {
		return nil
	}

	// Set NO_NEW_PRIVS (required for seccomp)
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no_new_privs: %w", err)
	}

	prog := &unix.SockFprog{
		Len:    uint16(len(filter)),
		Filter: &filter[0],
	}
	if _, _, errno := unix.Syscall(unix.SYS_PRCTL,
		unix.PR_SET_SECCOMP,
		uintptr(unix.SECCOMP_MODE_FILTER),
		uintptr(unsafe.Pointer(prog)),
	); errno != 0 {
		return fmt.Errorf("apply seccomp: %w", errno)
	}

	return nil
}

// baseSyscalls are always allowed regardless of policy.
// This list must be comprehensive enough for basic program execution
// (libc startup, dynamic linker, shell, common CLI tools, Python/Node/Ruby runtimes).
var baseSyscalls = []uint32{
	// ── Core I/O ──
	unix.SYS_READ, unix.SYS_WRITE, unix.SYS_CLOSE,
	unix.SYS_FSTAT, unix.SYS_LSEEK, unix.SYS_MMAP,
	unix.SYS_MPROTECT, unix.SYS_MUNMAP, unix.SYS_BRK,
	unix.SYS_RT_SIGACTION, unix.SYS_RT_SIGPROCMASK,
	unix.SYS_RT_SIGRETURN, unix.SYS_IOCTL,
	unix.SYS_ACCESS, unix.SYS_PIPE, unix.SYS_PIPE2,
	unix.SYS_SELECT, unix.SYS_POLL, unix.SYS_PPOLL,
	unix.SYS_PSELECT6,

	// ── Read/Write variants (git, python, many programs) ──
	unix.SYS_PREAD64, unix.SYS_READV, unix.SYS_PREADV, unix.SYS_PREADV2,
	unix.SYS_PWRITE64, unix.SYS_WRITEV, unix.SYS_PWRITEV, unix.SYS_PWRITEV2,

	// ── Filesystem basics (Landlock does path-level filtering) ──
	unix.SYS_OPEN, unix.SYS_OPENAT, unix.SYS_OPENAT2,
	unix.SYS_STAT, unix.SYS_LSTAT, unix.SYS_READLINK,
	unix.SYS_READLINKAT, unix.SYS_GETCWD,
	unix.SYS_CHDIR, unix.SYS_FCHDIR, // shell and many programs need chdir
	unix.SYS_GETDENTS, unix.SYS_GETDENTS64, unix.SYS_FCNTL,
	unix.SYS_NEWFSTATAT, unix.SYS_STATX,
	unix.SYS_STATFS, unix.SYS_FSTATFS,
	unix.SYS_FACCESSAT, unix.SYS_FACCESSAT2,
	unix.SYS_UMASK, // needed by make, gcc, any file-creating program

	// ── Memory management ──
	unix.SYS_FUTEX, unix.SYS_SET_ROBUST_LIST,
	unix.SYS_GET_ROBUST_LIST, unix.SYS_MREMAP,
	unix.SYS_MADVISE, unix.SYS_MINCORE,
	unix.SYS_MEMBARRIER,
	unix.SYS_MLOCK, unix.SYS_MLOCK2, unix.SYS_MUNLOCK, // GPG, SSH, Python hashlib
	unix.SYS_MSYNC,

	// ── Time ──
	unix.SYS_CLOCK_GETTIME, unix.SYS_GETTIMEOFDAY,
	unix.SYS_NANOSLEEP, unix.SYS_CLOCK_NANOSLEEP,
	unix.SYS_CLOCK_GETRES,
	unix.SYS_SETITIMER, unix.SYS_GETITIMER, // Python, many runtimes
	unix.SYS_ALARM,

	// ── Process info (read-only) ──
	unix.SYS_GETPID, unix.SYS_GETPPID, unix.SYS_GETUID,
	unix.SYS_GETGID, unix.SYS_GETEUID, unix.SYS_GETEGID,
	unix.SYS_GETGROUPS, unix.SYS_GETTID,
	unix.SYS_GETRESUID, unix.SYS_GETRESGID,
	unix.SYS_GETPGRP, unix.SYS_GETPGID, unix.SYS_GETSID,
	unix.SYS_SETPGID, unix.SYS_SETSID, // shell job control

	// ── Exit ──
	unix.SYS_EXIT, unix.SYS_EXIT_GROUP,

	// ── Dup ──
	unix.SYS_DUP, unix.SYS_DUP2, unix.SYS_DUP3,

	// ── Signals ──
	unix.SYS_SIGALTSTACK, unix.SYS_KILL, unix.SYS_TGKILL,
	unix.SYS_TKILL, // older glibc
	unix.SYS_RT_SIGTIMEDWAIT, unix.SYS_RT_SIGPENDING,
	unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO,

	// ── Misc core ──
	unix.SYS_ARCH_PRCTL, unix.SYS_SET_TID_ADDRESS,
	unix.SYS_WAIT4, unix.SYS_WAITID,
	unix.SYS_UNAME, unix.SYS_PRCTL,
	unix.SYS_GETRANDOM, unix.SYS_PRLIMIT64,
	unix.SYS_SCHED_GETAFFINITY, unix.SYS_SCHED_YIELD,
	unix.SYS_SCHED_GETSCHEDULER, unix.SYS_SCHED_GETPARAM,
	unix.SYS_RSEQ, unix.SYS_SYSINFO,

	// ── File locking (git, editors, databases) ──
	unix.SYS_FLOCK, unix.SYS_FADVISE64,

	// ── Event fd / signalfd / timerfd (various runtimes) ──
	unix.SYS_EVENTFD2, unix.SYS_SIGNALFD4, unix.SYS_TIMERFD_CREATE,
	unix.SYS_TIMERFD_SETTIME, unix.SYS_TIMERFD_GETTIME,

	// ── Epoll (Python, Node.js, Go, etc. I/O multiplexing) ──
	unix.SYS_EPOLL_CREATE1, unix.SYS_EPOLL_CTL,
	unix.SYS_EPOLL_WAIT, unix.SYS_EPOLL_PWAIT,

	// ── IPC (Python multiprocessing, C programs, RPM/yum) ──
	unix.SYS_SHMGET, unix.SYS_SHMAT, unix.SYS_SHMDT, unix.SYS_SHMCTL,
	unix.SYS_SEMGET, unix.SYS_SEMOP, unix.SYS_SEMCTL, unix.SYS_SEMTIMEDOP,
	unix.SYS_MSGGET, unix.SYS_MSGSND, unix.SYS_MSGRCV, unix.SYS_MSGCTL,

	// ── Inotify (git, file watchers) ──
	unix.SYS_INOTIFY_INIT1, unix.SYS_INOTIFY_ADD_WATCH, unix.SYS_INOTIFY_RM_WATCH,

	// ── Misc I/O (sendfile, splice for cp/cat/tee) ──
	unix.SYS_SENDFILE, unix.SYS_SPLICE, unix.SYS_TEE,
	unix.SYS_COPY_FILE_RANGE,
	unix.SYS_FALLOCATE, unix.SYS_FTRUNCATE,
	unix.SYS_UTIMENSAT, unix.SYS_FUTIMESAT,

	// ── Extended attribute reads (ls -la, cp -a, find, tar, git) ──
	// ls -la probes SELinux labels and POSIX ACLs on every entry via
	// lgetxattr/getxattr. Without these, ls shows "Operation not permitted"
	// for every file even though path rules allow stat. The file contents
	// remain protected by path-level rules (Landlock / bwrap mounts).
	unix.SYS_GETXATTR, unix.SYS_LGETXATTR, unix.SYS_FGETXATTR,
	unix.SYS_LISTXATTR, unix.SYS_LLISTXATTR, unix.SYS_FLISTXATTR,
}

// buildAllowedSyscalls creates the complete syscall whitelist based on capabilities.
func buildAllowedSyscalls(caps Capability) map[uint32]bool {
	allowed := make(map[uint32]bool)

	for _, sc := range baseSyscalls {
		allowed[sc] = true
	}

	// File create/delete (rename, link, mkdir, unlink, chmod, chown)
	if caps&CapFSCreate != 0 || caps&CapFSDelete != 0 || caps&CapFSWrite != 0 {
		for _, sc := range []uint32{
			unix.SYS_CREAT, unix.SYS_MKDIR, unix.SYS_MKDIRAT,
			unix.SYS_UNLINK, unix.SYS_UNLINKAT, unix.SYS_RMDIR,
			unix.SYS_SYMLINK, unix.SYS_SYMLINKAT,
			unix.SYS_LINK, unix.SYS_LINKAT,
			unix.SYS_RENAME, unix.SYS_RENAMEAT, unix.SYS_RENAMEAT2,
			unix.SYS_CHMOD, unix.SYS_FCHMOD, unix.SYS_FCHMODAT,
			unix.SYS_CHOWN, unix.SYS_FCHOWN, unix.SYS_FCHOWNAT,
			unix.SYS_MKNOD, unix.SYS_MKNODAT,
		} {
			allowed[sc] = true
		}
	}

	// Process management (needed for sh -c)
	if caps&CapSyscallProc != 0 {
		for _, sc := range []uint32{
			unix.SYS_EXECVE, unix.SYS_EXECVEAT,
			unix.SYS_CLONE, unix.SYS_CLONE3,
			unix.SYS_FORK, unix.SYS_VFORK,
			unix.SYS_GETRLIMIT, unix.SYS_SETRLIMIT,
		} {
			allowed[sc] = true
		}
	}

	// Network
	if caps&CapSyscallNet != 0 {
		for _, sc := range []uint32{
			unix.SYS_SOCKET, unix.SYS_CONNECT, unix.SYS_ACCEPT,
			unix.SYS_ACCEPT4, unix.SYS_BIND, unix.SYS_LISTEN,
			unix.SYS_SENDTO, unix.SYS_RECVFROM,
			unix.SYS_SENDMSG, unix.SYS_RECVMSG,
			unix.SYS_SETSOCKOPT, unix.SYS_GETSOCKOPT,
			unix.SYS_GETSOCKNAME, unix.SYS_GETPEERNAME,
			unix.SYS_SENDMMSG, unix.SYS_RECVMMSG,
			unix.SYS_SOCKETPAIR, unix.SYS_SHUTDOWN,
		} {
			allowed[sc] = true
		}
	}

	// Dangerous syscalls are NEVER added:
	// mount, umount, reboot, kexec, init_module, ptrace, etc.
	// setxattr/lsetxattr/fsetxattr and removexattr variants are also NOT added:
	// only read-side xattr syscalls (getxattr/listxattr families) are in
	// baseSyscalls — needed by ls -la, cp -a, git, tar — while modifying
	// xattrs (especially security.* / trusted.*) remains blocked.

	return allowed
}

// auditArchCurrent returns the AUDIT_ARCH constant for the current architecture.
func auditArchCurrent() (uint32, bool) {
	switch runtime.GOARCH {
	case "amd64":
		return 0xC000003E, true // AUDIT_ARCH_X86_64
	case "arm64":
		return 0xC00000B7, true // AUDIT_ARCH_AARCH64
	case "386":
		return 0x40000003, true // AUDIT_ARCH_I386
	default:
		return 0, false
	}
}

// buildSeccompBPF generates a BPF program that allows whitelisted syscalls
// and returns EPERM for everything else.
//
// For small allowlists (≤253 entries), uses a simple linear scan.
// For larger allowlists, uses a binary search tree approach with range
// checks to stay within BPF jump offset limits (uint8 max = 255).
func buildSeccompBPF(allowed map[uint32]bool) []unix.SockFilter {
	if len(allowed) == 0 {
		return nil
	}

	archConst, archOK := auditArchCurrent()
	if !archOK {
		return nil
	}

	sortedNrs := make([]uint32, 0, len(allowed))
	for nr := range allowed {
		sortedNrs = append(sortedNrs, nr)
	}
	sort.Slice(sortedNrs, func(i, j int) bool { return sortedNrs[i] < sortedNrs[j] })

	numChecks := len(sortedNrs)

	if numChecks <= 253 {
		return buildLinearBPF(archConst, sortedNrs)
	}

	return buildBSTBPF(archConst, sortedNrs)
}

// buildLinearBPF builds a simple linear-scan BPF filter (for ≤253 syscalls).
func buildLinearBPF(archConst uint32, sortedNrs []uint32) []unix.SockFilter {
	numChecks := len(sortedNrs)
	var insns []unix.SockFilter

	// [0] Load architecture
	insns = append(insns, unix.SockFilter{Code: BPF_LD | BPF_W | BPF_ABS, K: 4})
	// [1] Check architecture
	insns = append(insns, unix.SockFilter{
		Code: BPF_JMP | BPF_JEQ | BPF_K,
		K:    archConst,
		Jt:   0,
		Jf:   uint8(numChecks + 1),
	})
	// [2] Load syscall number
	insns = append(insns, unix.SockFilter{Code: BPF_LD | BPF_W | BPF_ABS, K: 0})

	// [3..N+2] Per-syscall checks
	for i, nr := range sortedNrs {
		insns = append(insns, unix.SockFilter{
			Code: BPF_JMP | BPF_JEQ | BPF_K,
			K:    nr,
			Jt:   uint8(numChecks - i), // jump to ALLOW
			Jf:   0,
		})
	}

	// Default ERRNO
	insns = append(insns, unix.SockFilter{
		Code: BPF_RET | BPF_K,
		K:    SECCOMP_RET_ERRNO | (uint32(unix.EPERM) & SECCOMP_RET_DATA),
	})
	// ALLOW
	insns = append(insns, unix.SockFilter{
		Code: BPF_RET | BPF_K,
		K:    SECCOMP_RET_ALLOW,
	})

	return insns
}

// buildBSTBPF builds a BPF filter using range-based partitioning to handle
// large allowlists (>253 syscalls) without exceeding BPF jump offset limits.
//
// Strategy: split the sorted syscall list into chunks of up to 200, use JGE
// comparisons to route into the correct chunk, then linear-scan within each chunk.
func buildBSTBPF(archConst uint32, sortedNrs []uint32) []unix.SockFilter {
	const chunkSize = 200

	// Split into chunks
	var chunks [][]uint32
	for i := 0; i < len(sortedNrs); i += chunkSize {
		end := i + chunkSize
		if end > len(sortedNrs) {
			end = len(sortedNrs)
		}
		chunks = append(chunks, sortedNrs[i:end])
	}

	// Phase 1: Build all chunk bodies first to know their sizes
	type chunkBody struct {
		insns []unix.SockFilter
	}
	bodies := make([]chunkBody, len(chunks))
	for ci, chunk := range chunks {
		var body []unix.SockFilter
		// Reload syscall number at start of each chunk
		body = append(body, unix.SockFilter{Code: BPF_LD | BPF_W | BPF_ABS, K: 0})
		n := len(chunk)
		for i, nr := range chunk {
			jt := uint8(n - i) // distance to ALLOW (past remaining checks + ERRNO)
			body = append(body, unix.SockFilter{
				Code: BPF_JMP | BPF_JEQ | BPF_K,
				K:    nr,
				Jt:   jt,
				Jf:   0,
			})
		}
		// ERRNO at end of this chunk
		body = append(body, unix.SockFilter{
			Code: BPF_RET | BPF_K,
			K:    SECCOMP_RET_ERRNO | (uint32(unix.EPERM) & SECCOMP_RET_DATA),
		})
		// ALLOW at end of this chunk
		body = append(body, unix.SockFilter{
			Code: BPF_RET | BPF_K,
			K:    SECCOMP_RET_ALLOW,
		})
		bodies[ci] = chunkBody{insns: body}
	}

	// Phase 2: Build the dispatch header
	// Header: [0] LD arch, [1] JEQ arch, [2] LD nr, [3..3+nChunks-1] JGE dispatchers
	// After header: ERRNO return, then chunk bodies concatenated
	numDispatch := len(chunks)
	headerLen := 3 + numDispatch + 1 // 3 (load arch+check+load nr) + dispatchers + 1 (default ERRNO)

	var insns []unix.SockFilter

	// [0] Load architecture
	insns = append(insns, unix.SockFilter{Code: BPF_LD | BPF_W | BPF_ABS, K: 4})

	// [1] Check architecture → if mismatch, jump to the default ERRNO right after dispatch
	archMismatchDist := numDispatch + 1 // skip load_nr + dispatchers to reach ERRNO
	if archMismatchDist > 255 {
		archMismatchDist = 255
	}
	insns = append(insns, unix.SockFilter{
		Code: BPF_JMP | BPF_JEQ | BPF_K,
		K:    archConst,
		Jt:   0,
		Jf:   uint8(archMismatchDist),
	})

	// [2] Load syscall number
	insns = append(insns, unix.SockFilter{Code: BPF_LD | BPF_W | BPF_ABS, K: 0})

	// [3..3+nChunks-1] Dispatch: for each chunk (except last), JGE to skip to next range
	// We process in reverse: check if nr >= chunks[nChunks-1][0], then chunks[nChunks-2][0], etc.
	// Actually simpler: check in order — if nr < chunks[1][0], go to chunk 0; if nr < chunks[2][0], go to chunk 1; etc.
	// But BPF_JGE is "jump if >=". We use: for each chunk boundary, JGE chunks[i+1][0] skips chunk i.
	//
	// Compute offsets: dispatch instruction at position (3+i), chunk bodies start at headerLen.
	// Offset from dispatch[i] to chunk[i] body start = (headerLen - (3+i+1)) + sum(bodies[0..i-1])
	chunkOffsets := make([]int, len(chunks))
	offset := 0
	for ci := range chunks {
		chunkOffsets[ci] = offset
		offset += len(bodies[ci].insns)
	}

	// For dispatch: we use forward jumps. At dispatch instruction index (3+di),
	// the default fall-through goes to the next dispatch instruction.
	// The last dispatch falls through to the default ERRNO, then chunk 0.
	// We want: if nr >= chunks[di+1].min, jump forward to dispatch[di+1] (just fall through = Jf=0).
	// Actually let's use a simpler approach: unconditional jump table via JGE.
	//
	// For each chunk i (from last to first), check if nr >= chunk[i].min.
	// If yes, jump to chunk[i] body. If no, continue to check chunk[i-1].
	// So we iterate in reverse order for dispatch.
	for di := len(chunks) - 1; di >= 0; di-- {
		dispatchIdx := 3 + (len(chunks) - 1 - di) // position in instruction array

		// Calculate jump distance from this instruction to chunk[di] body start
		// Current position in final insns = dispatchIdx
		// ERRNO is at headerLen - 1
		// chunk[di] body starts at headerLen + chunkOffsets[di]
		jumpDist := (headerLen + chunkOffsets[di]) - (dispatchIdx + 1)
		if jumpDist < 0 || jumpDist > 255 {
			// Shouldn't happen with chunk size 200, but safety check
			jumpDist = 0
		}

		insns = append(insns, unix.SockFilter{
			Code: BPF_JMP | BPF_JGE | BPF_K,
			K:    chunks[di][0], // minimum syscall nr in this chunk
			Jt:   uint8(jumpDist),
			Jf:   0, // continue to next check
		})
	}

	// Default ERRNO (no chunk matched)
	insns = append(insns, unix.SockFilter{
		Code: BPF_RET | BPF_K,
		K:    SECCOMP_RET_ERRNO | (uint32(unix.EPERM) & SECCOMP_RET_DATA),
	})

	// Append all chunk bodies
	for _, body := range bodies {
		insns = append(insns, body.insns...)
	}

	return insns
}

// BPF instruction constants
const (
	BPF_LD  = 0x00
	BPF_JMP = 0x05
	BPF_RET = 0x06
	BPF_W   = 0x00
	BPF_ABS = 0x20
	BPF_JEQ = 0x10
	BPF_JGE = 0x30
	BPF_K   = 0x00

	SECCOMP_RET_ALLOW = 0x7fff0000
	SECCOMP_RET_ERRNO = 0x00050000
	SECCOMP_RET_DATA  = 0x0000ffff
)
