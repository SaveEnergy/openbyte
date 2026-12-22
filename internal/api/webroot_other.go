//go:build !linux

package api

import (
	"net/http"
	"os"
)

type webRootFD struct{}

func openLocalWebRoot(name string) (webRootFile, error) {
	return statWebRootFile(os.Open(name))
}

func (f *webRootFile) body() http.File { return f.file }
func (f *webRootFile) close()          { f.file.Close() }
