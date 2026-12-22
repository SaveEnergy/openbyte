package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type webRootFD struct {
	fd   int
	name string
}

// Localize has already checked each suffix is a clean relative path.
// Clean the directory once and store the terminating NUL with each path.
func webRootPaths(dir string) func(string) webRootPath {
	prefix := filepath.Clean(dir)
	if prefix == "." {
		prefix = ""
	} else if prefix != "/" {
		prefix += "/"
	}
	return func(local string) webRootPath {
		path := prefix + local + "\x00"
		if strings.IndexByte(path, 0) != len(path)-1 {
			return ""
		}
		return webRootPath(path)
	}
}

// Match syscall.Open's openat flags and current-directory semantics. The
// kernel only reads the path. Keep the pointer conversion in the Syscall6
// argument so the backing string stays live through the blocking call.
func openWebRootFD(ptr *byte) (int, error) {
	const flags = syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_LARGEFILE
	cwd := unix.AT_FDCWD
	for {
		fd, _, errno := syscall.Syscall6(syscall.SYS_OPENAT, uintptr(cwd), uintptr(unsafe.Pointer(ptr)), flags, 0, 0, 0)
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return -1, errno
		}
		return int(fd), nil
	}
}

// Regular files cannot register with epoll. Open for reading on every
// request, but defer the Go file wrapper until we actually need the body.
func openLocalWebRoot(path webRootPath) (webRootFile, error) {
	name, ok := strings.CutSuffix(string(path), "\x00")
	if !ok {
		return webRootFile{}, syscall.EINVAL
	}
	fd, err := openWebRootFD(unsafe.StringData(string(path)))
	if err != nil {
		return webRootFile{}, err
	}
	var st syscall.Stat_t
	err = syscall.Fstat(fd, &st)
	for err == syscall.EINTR {
		err = syscall.Fstat(fd, &st)
	}
	if err != nil {
		syscall.Close(fd)
		return webRootFile{}, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		// Let os.NewFile use the poller for pipes as os.Open does.
		_ = syscall.SetNonblock(fd, true)
	}
	return webRootFile{
		local:   webRootFD{fd: fd, name: name},
		size:    st.Size,
		modTime: time.Unix(st.Mtim.Unix()),
	}, nil
}

func (f *webRootFile) body() http.File {
	if f.file == nil {
		// The wrapper takes ownership of the already checked descriptor.
		f.file = os.NewFile(uintptr(f.local.fd), f.local.name)
	}
	return f.file
}

func (f *webRootFile) close() {
	if f.file != nil {
		f.file.Close()
	} else {
		syscall.Close(f.local.fd)
	}
}
