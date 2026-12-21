package web

import "embed"

// StandaloneBundlePrefix marks a page bundle with no relative imports
// or worker URLs. The server removes this build metadata before serving it.
const StandaloneBundlePrefix = "// openByte:standalone\n"

//go:embed *.html *.css *.js *.svg fonts/* themes/*.webp themes/*.svg
var Assets embed.FS

// AssetRevisions is private build metadata. Plain Go builds use the empty
// manifest and prepare the source graph at startup.
//
//go:embed revisions.json
var AssetRevisions []byte

// Keep editor files and the stylesheet sources out of the public allowlist.
//
//go:embed admin/* themes/*.css
var ThemeFiles embed.FS
