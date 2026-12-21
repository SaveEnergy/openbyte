package api

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
	"sync"

	"github.com/saveenergy/openbyte/web"
)

type assetRelease struct {
	files     map[string][]byte
	revisions web.Revisions
	cssURLs   *strings.Replacer
}

var embeddedRelease = sync.OnceValue(buildEmbeddedRelease)

func buildEmbeddedRelease() *assetRelease {
	var revisions web.Revisions
	if err := json.Unmarshal(web.AssetRevisions, &revisions); err != nil {
		panic("read embedded asset revisions: " + err.Error())
	}
	return buildAssetRelease(web.ReadAssets(web.Assets), revisions)
}

func buildAssetRelease(files map[string][]byte, revisions web.Revisions) *assetRelease {
	var cssURLs *strings.Replacer
	if len(revisions) == 0 {
		revisions, cssURLs = web.Prepare(files)
	} else {
		cssURLs = revisions.CSSReplacer()
	}
	// Only the embedded public files may define versioned routes. Reject
	// incomplete or extra manifest entries before registering any patterns.
	versioned := 0
	for name, data := range files {
		switch path.Ext(name) {
		case ".js":
			files[name] = bytes.TrimPrefix(data, []byte(web.StandaloneBundlePrefix))
			fallthrough
		case ".woff2", ".webp", ".svg", ".css":
			if !validRevision(revisions[name]) {
				panic("missing or invalid embedded revision for " + name)
			}
			versioned++
		}
	}
	if versioned != len(revisions) {
		panic("unexpected embedded asset revision")
	}
	return &assetRelease{files: files, revisions: revisions, cssURLs: cssURLs}
}

// PrepareAssets lets server startup overlap the immutable release build with
// opening SQLite. Routers and themes also wait for the same completed release.
func PrepareAssets() {
	embeddedRelease()
}

func (release *assetRelease) url(name string) string {
	return release.revisions.URL(name)
}

func (release *assetRelease) rewriteCSS(data []byte) []byte {
	return web.RewriteCSS(release.cssURLs, data)
}

func validRevision(revision string) bool {
	if len(revision) != 2*web.RevisionBytes {
		return false
	}
	for _, c := range revision {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
