package web

import "embed"

//go:embed *.html *.css *.js *.svg fonts/* themes/*.webp themes/*.svg
var Assets embed.FS

// Keep editor files and the stylesheet sources out of the public allowlist.
//
//go:embed admin/* themes/*.css
var ThemeFiles embed.FS
