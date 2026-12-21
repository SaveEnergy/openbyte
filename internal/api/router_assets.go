package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/saveenergy/openbyte/web"
)

const revisionBytes = 12

type assetRelease struct {
	files     map[string][]byte
	revisions map[string]string
	cssURLs   *strings.Replacer
}

var embeddedRelease = sync.OnceValue(buildEmbeddedRelease)

func buildEmbeddedRelease() *assetRelease {
	var digests assetDigests
	if err := json.Unmarshal(web.AssetDigests, &digests); err != nil {
		panic("read embedded asset digests: " + err.Error())
	}
	release := buildAssetRelease(web.Assets, embeddedAssetNames(), digests)
	return &release
}

// PrepareAssets lets server startup overlap the immutable release build with
// opening SQLite. Routers and themes also wait for the same completed release.
func PrepareAssets() {
	embeddedRelease()
}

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

type assetDigests map[string][]byte

func (d assetDigests) sum(name string, data []byte) [sha256.Size]byte {
	if sum := d[name]; len(sum) == sha256.Size {
		return [sha256.Size]byte(sum)
	}
	return sha256.Sum256(data)
}

func digestRevision(digest [sha256.Size]byte) string {
	return hex.EncodeToString(digest[:revisionBytes])
}

func contentRevision(data []byte) string {
	return digestRevision(sha256.Sum256(data))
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

func buildAssetRelease(files fs.FS, names []string, digests assetDigests) assetRelease {
	release := assetRelease{
		files:     make(map[string][]byte, len(names)),
		revisions: make(map[string]string, len(names)),
	}
	// Relative module imports and the worker inherit one JavaScript prefix.
	// Fonts and theme images have no dependencies and can be cached separately.
	scripts := sha256.New()
	var imports, cssURLs []string
	var cssSize int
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
				release.revisions[name] = digestRevision(digests.sum(name, bundle))
				continue
			}
			digest := digests.sum(name, data)
			scripts.Write([]byte(name))
			scripts.Write([]byte{0})
			scripts.Write(digest[:])
		case ".css":
			if name != "site.css" {
				cssSize += len(data)
				imports = append(imports, `@import "`+name+`";`, string(data))
			}
		case ".woff2", ".webp", ".svg":
			release.revisions[name] = digestRevision(digests.sum(name, data))
			url := `url("` + release.url(name) + `")`
			// esbuild can remove quotes around simple CSS URLs.
			for _, ref := range []string{name, "/" + name} {
				cssURLs = append(cssURLs, `url("`+ref+`")`, url, "url("+ref+")", url)
			}
		}
	}
	release.cssURLs = strings.NewReplacer(cssURLs...)
	if site, ok := release.files["site.css"]; ok {
		release.files["site.css"] = expandCSS(strings.NewReplacer(imports...), site, cssSize)
	}

	scriptRevision := hex.EncodeToString(scripts.Sum(nil)[:revisionBytes])
	// Each versioned file has four href/src pairs, with and without a leading slash.
	links := make([]string, 0, 8*len(names))
	for _, name := range names {
		switch path.Ext(name) {
		case ".js":
			if release.revisions[name] == "" {
				release.revisions[name] = scriptRevision
			}
		case ".css":
			// Hash the delivered CSS, including expanded imports and font URLs.
			data := release.rewriteCSS(release.files[name])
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
	// Reuse the workspace, keeping only a right-sized copy of each finished page.
	var page bytes.Buffer
	for _, name := range names {
		if path.Ext(name) == ".html" {
			page.Reset()
			_, _ = replace.WriteString(&page, string(release.files[name]))
			release.files[name] = bytes.Clone(page.Bytes())
		}
	}
	return release
}

func expandCSS(r *strings.Replacer, data []byte, extra int) []byte {
	var buf bytes.Buffer
	buf.Grow(len(data) + extra)
	_, _ = r.WriteString(&buf, string(data))
	return buf.Bytes()
}

func (release *assetRelease) rewriteCSS(data []byte) []byte {
	count := bytes.Count(data, []byte("url("))
	if count == 0 {
		return data
	}
	// Allow for a revision prefix and quotes around each unquoted URL.
	const growth = len("/assets/") + 2*revisionBytes + len("/") + 2
	return expandCSS(release.cssURLs, data, count*growth)
}
