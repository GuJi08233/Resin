package proxy

import "syscall"

// Windows defines separate errno values for Winsock and POSIX socket errors.
func socketErrno(errno syscall.Errno) syscall.Errno {
	switch errno {
	case syscall.WSAECONNRESET:
		return syscall.ECONNRESET
	case syscall.WSAECONNABORTED:
		return syscall.ECONNABORTED
	}
	return errno
}
