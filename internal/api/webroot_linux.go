package api

import (
	"net/http"
	"os"
	"syscall"
	"time"
)

type webRootFD struct {
	fd   int
	name string
}

// Regular files cannot register with epoll. Open for reading on every
// request, but defer the Go file wrapper until we actually need the body.
func openLocalWebRoot(name string) (webRootFile, error) {
	fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	for err == syscall.EINTR {
		fd, err = syscall.Open(name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	}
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
