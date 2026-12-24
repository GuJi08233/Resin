//go:build !windows

package proxy

import "syscall"

func socketErrno(errno syscall.Errno) syscall.Errno { return errno }
