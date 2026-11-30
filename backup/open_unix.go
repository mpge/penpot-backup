//go:build !windows

package backup

import (
	"os"
	"syscall"
)

// openFlags never waits, so a pipe placed among the assets cannot stop a backup.
const openFlags = os.O_RDONLY | syscall.O_NONBLOCK
