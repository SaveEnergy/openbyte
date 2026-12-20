package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/saveenergy/openbyte/web"
)

const revisionBytes = 12

type assetRelease struct {
	files     map[string][]byte
	revisions map[string]string
	cssURLs   *strings.Replacer
}

var embeddedRelease = buildAssetRelease(web.Assets, embeddedAssetNames())

func embeddedAssetNames() []string {
	var names []string
	err := fs.WalkDir(web.Assets, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			names = append(names, name)
		}
		return nil
	})
	if err != nil {
		panic("read embedded web assets: " + err.Error())
	}
	slices.Sort(names)
	return names
}

func (release *assetRelease) url(name string) string {
	return "/assets/" + release.revisions[name] + "/" + name
}

func contentRevision(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:revisionBytes])
}

func validRevision(revision string) bool {
	if len(revision) != 2*revisionBytes {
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
	release := assetRelease{
		files:     make(map[string][]byte, len(names)),
		revisions: make(map[string]string, len(names)),
	}
	// Relative module imports and the worker inherit one JavaScript prefix.
	// Fonts and theme images have no dependencies and can be cached separately.
	scripts := sha256.New()
	var imports, cssURLs []string
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			panic(err)
		}
		release.files[name] = data
		switch path.Ext(name) {
		case ".js":
			if bundle, ok := bytes.CutPrefix(data, []byte(web.StandaloneBundlePrefix)); ok {
				release.files[name] = bundle
				release.revisions[name] = contentRevision(bundle)
				continue
			}
			digest := sha256.Sum256(data)
			scripts.Write([]byte(name))
			scripts.Write([]byte{0})
			scripts.Write(digest[:])
		case ".css":
			if name != "site.css" {
				imports = append(imports, `@import "`+name+`";`, string(data))
			}
		case ".woff2", ".webp", ".svg":
			release.revisions[name] = contentRevision(data)
			url := `url("` + release.url(name) + `")`
			// esbuild can remove quotes around simple CSS URLs.
			for _, ref := range []string{name, "/" + name} {
				cssURLs = append(cssURLs, `url("`+ref+`")`, url, "url("+ref+")", url)
			}
		}
	}
	release.cssURLs = strings.NewReplacer(cssURLs...)
	if site, ok := release.files["site.css"]; ok {
		release.files["site.css"] = []byte(strings.NewReplacer(imports...).Replace(string(site)))
	}

	scriptRevision := hex.EncodeToString(scripts.Sum(nil)[:revisionBytes])
	var links []string
	for _, name := range names {
		switch path.Ext(name) {
		case ".js":
			if release.revisions[name] == "" {
				release.revisions[name] = scriptRevision
			}
		case ".css":
			// Hash the delivered CSS, including expanded imports and font URLs.
			data := []byte(release.cssURLs.Replace(string(release.files[name])))
			release.files[name] = data
			release.revisions[name] = contentRevision(data)
		}
		if release.revisions[name] == "" {
			continue
		}
		// Preloads must use the same URL as the consuming script or stylesheet.
		url := release.url(name) + `"`
		for _, attr := range []string{`href="`, `src="`} {
			links = append(links, attr+"/"+name+`"`, attr+url, attr+name+`"`, attr+url)
		}
	}
	replace := strings.NewReplacer(links...)
	for _, name := range names {
		if path.Ext(name) == ".html" {
			release.files[name] = []byte(replace.Replace(string(release.files[name])))
		}
	}
	return release
}
