package web

// ReleaseFiles returns the public files for server setup. Each call owns
// its map, but the bytes are read-only. The release overlay replaces this
// implementation with slices embedded directly in the binary.
func ReleaseFiles() map[string][]byte {
	return ReadAssets(Assets)
}
