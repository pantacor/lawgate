package report

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestJUnitOpenDoesNotBlockOnFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.xml")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		file, err := openJUnitFile(path)
		if err == nil {
			err = file.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opening a FIFO blocked without a writer")
	}
}
