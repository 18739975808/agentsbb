//go:build !windows

package supervisor

import "syscall"

func hiddenWindowAttr() *syscall.SysProcAttr { return nil }
