package api

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWebRootFileOwnership(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "site.css")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, read := range []bool{false, true} {
		f, err := openLocalWebRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		fd := f.local.fd
		func() {
			defer f.close()
			if f.file != nil || f.size != 5 {
				t.Fatal("expected metadata without a file wrapper")
			}
			if !read {
				return
			}
			// A save between checking metadata and reading the body must
			// not supply new bytes under the previous file's headers.
			next := filepath.Join(dir, "update")
			if err := os.WriteFile(next, []byte("second"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(next, path); err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(f.body())
			if err != nil || string(data) != "first" {
				t.Fatalf("read %q after replacement, error %v", data, err)
			}
		}()
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != syscall.EBADF {
			t.Fatalf("read=%t: stat after close returned %v, want EBADF", read, err)
		}
	}
}
