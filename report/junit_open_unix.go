//go:build unix

package report

import (
	"os"
	"syscall"
)

func openJUnitFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
