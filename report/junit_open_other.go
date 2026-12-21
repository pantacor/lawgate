//go:build !unix

package report

import "os"

func openJUnitFile(path string) (*os.File, error) {
	return os.Open(path)
}
