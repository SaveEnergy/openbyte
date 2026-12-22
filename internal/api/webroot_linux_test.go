package api

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWebRootPaths(t *testing.T) {
	for _, dir := range []string{"", ".", "/", "web/", "..", "../web", "/var/www/../web//", "data ü"} {
		path := webRootPaths(dir)
		for _, name := range []string{"site.css", "themes/fir.svg"} {
			if got, want := string(path(name)), filepath.Join(dir, name)+"\x00"; got != want {
				t.Errorf("path = %q, want %q", got, want)
			}
		}
	}
	if webRootPaths("dir\x00extra")("site.css") != "" || webRootPaths("dir")("site.css\x00extra") != "" {
		t.Fatal("embedded NUL must not truncate a path")
	}
	if _, err := openLocalWebRoot("unterminated"); err != syscall.EINVAL {
		t.Fatalf("unterminated path: %v", err)
	}
}

func TestWebRootFileOwnership(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "site.css")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	prepared := webRootPaths(dir)("site.css")
	for _, read := range []bool{false, true} {
		f, err := openLocalWebRoot(prepared)
		if err != nil {
			t.Fatal(err)
		}
		fd := f.local.fd
		func() {
			defer f.close()
			if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
				t.Fatalf("expected close-on-exec, flags %d, error %v", flags, err)
			}
			if f.file != nil || f.size != 5 || f.local.name != path {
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
