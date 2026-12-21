//go:build darwin

package mediafile

import (
	"errors"
	"os"
	"syscall"
)

// Reading a macOS SF_DATALESS stub may block until the provider downloads it.
const sfDataless = 0x40000000

func Materialized(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	return stat.Flags&sfDataless == 0
}

func ReadWouldBlock(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK)
}
