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
	files    map[string][]byte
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
	var imports []string
	for _, name := range names {
		if versionedAsset(name) {
			data := read(name)
			digest := sha256.Sum256(data)
			hash.Write([]byte(name))
			hash.Write([]byte{0})
			hash.Write(digest[:])
			if path.Ext(name) == ".css" && name != "site.css" {
				imports = append(imports, `@import "`+name+`";`, string(data))
			}
		}
	}
	release := assetRelease{revision: hex.EncodeToString(hash.Sum(nil)[:12]), files: make(map[string][]byte)}
	var links []string
	for _, name := range names {
		if !versionedAsset(name) {
			continue
		}
		// Module preloads and script tags must resolve to the same URL.
		url := "/assets/" + release.revision + "/" + name + `"`
		for _, attr := range []string{`href="`, `src="`} {
			links = append(links, attr+"/"+name+`"`, attr+url, attr+name+`"`, attr+url)
		}
	}
	// Only expand the flat, same-directory imports in the embedded stylesheet.
	// Dynamic branding and WEB_ROOT files keep their normal request paths.
	replace := strings.NewReplacer(links...)
	for _, name := range names {
		if name == "site.css" {
			release.files[name] = []byte(strings.NewReplacer(imports...).Replace(string(read(name))))
		} else if path.Ext(name) == ".html" {
			release.files[name] = []byte(replace.Replace(string(read(name))))
		}
	}
	return release
}
