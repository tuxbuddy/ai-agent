//go:build darwin

package shell

import "golang.org/x/sys/unix"

// termios ioctl 命令随平台不同：darwin(BSD) 用 TIOCGETA/TIOCSETA。
const (
	ioctlReadTermios  = unix.TIOCGETA
	ioctlWriteTermios = unix.TIOCSETA
)
