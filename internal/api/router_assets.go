package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/saveenergy/openbyte/web"
)

// Use one content revision for the whole module graph. Relative imports,
// Worker URLs and font URLs inherit the same prefix without a bundler.
type assetRelease struct {
	revision string
	pages    map[string][]byte
}

var embeddedRelease = buildAssetRelease(web.Assets, slices.Sorted(maps.Keys(embeddedStaticAssets)))

func versionedAsset(name string) bool {
	switch path.Ext(name) {
	case ".js", ".css", ".woff2":
		return true
	}
	return false
}

func (release *assetRelease) validRevision(revision string) bool {
	if len(revision) != len(release.revision) {
		return false
	}
	for _, c := range revision {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func buildAssetRelease(files fs.FS, names []string) assetRelease {
	read := func(name string) []byte {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			panic(err)
		}
		return data
	}
	hash := sha256.New()
	for _, name := range names {
		if versionedAsset(name) {
			digest := sha256.Sum256(read(name))
			hash.Write([]byte(name))
			hash.Write([]byte{0})
			hash.Write(digest[:])
		}
	}
	release := assetRelease{revision: hex.EncodeToString(hash.Sum(nil)[:12]), pages: make(map[string][]byte)}
	var links []string
	for _, name := range names {
		if !versionedAsset(name) {
			continue
		}
		attr := `href="`
		if path.Ext(name) == ".js" {
			attr = `src="`
		}
		url := attr + "/assets/" + release.revision + "/" + name + `"`
		links = append(links, attr+"/"+name+`"`, url, attr+name+`"`, url)
	}
	// Only the embedded HTML entry points are transformed. Dynamic branding,
	// legal links, APIs, and WEB_ROOT content keep their original URLs.
	replace := strings.NewReplacer(links...)
	for _, name := range names {
		if path.Ext(name) == ".html" {
			release.pages[name] = []byte(replace.Replace(string(read(name))))
		}
	}
	return release
}
