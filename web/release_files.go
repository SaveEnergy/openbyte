package web

// ReleaseFiles returns the prepared public files and their revisions. Each
// call owns both maps. The release overlay embeds the prepared bytes directly,
// so callers must treat the byte slices as read-only.
func ReleaseFiles() (map[string][]byte, Revisions) {
	files := ReadAssets(Assets)
	return files, Prepare(files)
}
