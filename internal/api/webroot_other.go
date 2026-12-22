//go:build !linux

package api

import (
	"net/http"
	"os"
	"path/filepath"
)

type webRootFD struct{}

func webRootPaths(dir string) func(string) webRootPath {
	return func(local string) webRootPath { return webRootPath(filepath.Join(dir, local)) }
}

func openLocalWebRoot(path webRootPath) (webRootFile, error) {
	return statWebRootFile(os.Open(string(path)))
}

func (f *webRootFile) body() http.File { return f.file }
func (f *webRootFile) close()          { f.file.Close() }
