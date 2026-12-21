package web

import "embed"

// StandaloneBundlePrefix marks a page bundle with no relative imports
// or worker URLs. The server removes this build metadata before serving it.
const StandaloneBundlePrefix = "// openByte:standalone\n"

//go:embed *.html *.css *.js *.svg fonts/* themes/*.webp themes/*.svg
var Assets embed.FS

// AssetDigests contains build-time SHA-256 sums, separate from the public
// files. Plain Go builds use the empty manifest and hash the sources at startup.
//
//go:embed digests.json
var AssetDigests []byte

// Keep editor files and the stylesheet sources out of the public allowlist.
//
//go:embed admin/* themes/*.css
var ThemeFiles embed.FS
