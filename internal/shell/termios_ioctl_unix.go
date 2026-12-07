//go:build !darwin

package shell

import "golang.org/x/sys/unix"

// termios ioctl 命令随平台不同：Linux 用 TCGETS/TCSETS。
const (
	ioctlReadTermios  = unix.TCGETS
	ioctlWriteTermios = unix.TCSETS
)
