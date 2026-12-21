//go:build !darwin

package mediafile

import "os"

func Materialized(os.FileInfo) bool { return true }

func ReadWouldBlock(error) bool { return false }
