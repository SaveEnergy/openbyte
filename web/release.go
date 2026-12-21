package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
)

// RevisionBytes is the length of the SHA-256 prefix in a versioned URL.
const RevisionBytes = 12

// ReadAssets returns private copies so the builder can replace source files
// with bundles without writing to the source directory.
func ReadAssets(source fs.FS) map[string][]byte {
	files := make(map[string][]byte)
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		files[name] = data
		return nil
	})
	if err != nil {
		panic("read embedded web assets: " + err.Error())
	}
	return files
}

// Revisions maps public filenames to the revisions used by pages and preloads.
type Revisions map[string]string

const assetPrefix = "/assets/"

func (r Revisions) URL(name string) string {
	return assetPrefix + r[name] + "/" + name
}

func contentRevision(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:RevisionBytes])
}

// Prepare expands stylesheets and rewrites page links in place. It returns
// the resulting revisions for page preloads and dynamic theme CSS.
func Prepare(files map[string][]byte) Revisions {
	names := slices.Sorted(maps.Keys(files))
	revisions := make(Revisions, len(names))
	// Relative module imports and the worker inherit one JavaScript prefix.
	// Fonts and theme images have no dependencies and can be cached separately.
	scripts := sha256.New()
	var imports []string
	var cssSize int
	for _, name := range names {
		data := files[name]
		switch path.Ext(name) {
		case ".js":
			if bundle, ok := bytes.CutPrefix(data, []byte(StandaloneBundlePrefix)); ok {
				revisions[name] = contentRevision(bundle)
				continue
			}
			digest := sha256.Sum256(data)
			scripts.Write([]byte(name))
			scripts.Write([]byte{0})
			scripts.Write(digest[:])
		case ".css":
			if name != "site.css" {
				cssSize += len(data)
				imports = append(imports, `@import "`+name+`";`, string(data))
			}
		case ".woff2", ".webp", ".svg":
			revisions[name] = contentRevision(data)
		}
	}
	if site, ok := files["site.css"]; ok {
		files["site.css"] = expandCSS(strings.NewReplacer(imports...), site, cssSize)
	}

	scriptRevision := hex.EncodeToString(scripts.Sum(nil)[:RevisionBytes])
	// Each versioned file has four href/src pairs, with and without a leading slash.
	links := make([]string, 0, 8*len(names))
	for _, name := range names {
		switch path.Ext(name) {
		case ".js":
			if revisions[name] == "" {
				revisions[name] = scriptRevision
			}
		case ".css":
			// Hash the delivered CSS, including expanded imports and font URLs.
			data := revisions.RewriteCSS(files[name])
			files[name] = data
			revisions[name] = contentRevision(data)
		}
		if revisions[name] == "" {
			continue
		}
		// Preloads must use the same URL as the consuming script or stylesheet.
		url := revisions.URL(name) + `"`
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
			_, _ = replace.WriteString(&page, string(files[name]))
			files[name] = bytes.Clone(page.Bytes())
		}
	}
	return revisions
}

func expandCSS(r *strings.Replacer, data []byte, extra int) []byte {
	var buf bytes.Buffer
	buf.Grow(len(data) + extra)
	_, _ = r.WriteString(&buf, string(data))
	return buf.Bytes()
}

// RewriteCSS replaces local font and artwork links with their immutable URLs.
func (r Revisions) RewriteCSS(data []byte) []byte {
	const prefix = "url("
	const growth = len(assetPrefix) + 2*RevisionBytes + len("/") + 2
	// Only allocate for a match. Keep unmatched references in data while
	// search advances, so the surrounding CSS is copied just once.
	var out []byte
	for search := data; ; {
		_, ref, ok := bytes.Cut(search, []byte(prefix))
		if !ok {
			break
		}
		name, revision, rest := r.cssAsset(ref)
		if name == "" {
			search = ref
			continue
		}
		if out == nil {
			out = make([]byte, 0, len(data)+growth*bytes.Count(data, []byte(prefix)))
		}
		out = append(out, data[:len(data)-len(ref)]...)
		out = append(out, `"`+assetPrefix...)
		out = append(out, revision...)
		out = append(out, '/')
		out = append(out, name...)
		out = append(out, `")`...)
		search, data = rest, rest
	}
	if out == nil {
		return data
	}
	return append(out, data...)
}

// Match the exact path and closing delimiter. A filename can contain
// parentheses and esbuild may remove quotes around simple URLs.
func (r Revisions) cssAsset(ref []byte) (string, string, []byte) {
	end := ")"
	if unquoted, ok := bytes.CutPrefix(ref, []byte(`"`)); ok {
		ref, end = unquoted, `")`
	}
	ref = bytes.TrimPrefix(ref, []byte("/"))
	for name, revision := range r {
		tail, ok := bytes.CutPrefix(ref, []byte(name))
		if !ok {
			continue
		}
		if rest, ok := bytes.CutPrefix(tail, []byte(end)); ok {
			switch path.Ext(name) {
			case ".woff2", ".webp", ".svg":
				return name, revision, rest
			}
		}
	}
	return "", "", nil
}
