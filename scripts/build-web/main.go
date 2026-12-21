// Command build-web prepares a Go embed overlay for release binaries.
// Leave web/ untouched so development and ordinary Go builds always use source.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/saveenergy/openbyte/web"
)

const out = "bin/web"

func main() {
	for _, dir := range []string{"themes", "fonts"} {
		if err := os.MkdirAll(filepath.Join(out, dir), 0755); err != nil {
			log.Fatal(err)
		}
	}
	files := make(map[string]string)
	write := func(name string, data []byte) {
		target := filepath.Join(out, name)
		if err := os.WriteFile(target, data, 0644); err != nil {
			log.Fatal(err)
		}
		files[filepath.Join("web", name)] = target
	}
	digests := make(map[string][]byte)
	writeHashed := func(name string, data []byte) {
		write(name, data)
		if path.Ext(name) == ".js" {
			data = bytes.TrimPrefix(data, []byte(web.StandaloneBundlePrefix))
		}
		sum := sha256.Sum256(data)
		digests[name] = sum[:]
	}

	// Minify state separately so direct imports and the page share one instance.
	// The worker runs in a separate realm and needs no external imports.
	for _, entry := range []string{"openbyte.js", "state.js", "results.js", "privacy.js", "speedtest-worker.js"} {
		options := api.BuildOptions{
			EntryPoints:       []string{filepath.Join("web", entry)},
			Bundle:            true,
			Format:            api.FormatESModule,
			Target:            api.ES2022,
			LogLevel:          api.LogLevelWarning,
			MinifyIdentifiers: true,
			MinifyWhitespace:  true,
			MinifySyntax:      true,
		}
		// Direct imports have no catalog selection and keep every key.
		switch entry {
		case "openbyte.js":
			options.External = []string{"./state.js"}
			options.Define = map[string]string{"import.meta.catalog": `"speedtest"`}
		case "results.js":
			options.Define = map[string]string{"import.meta.catalog": `"results"`}
		case "privacy.js":
			options.Define = map[string]string{"import.meta.catalog": `"privacy"`}
		}
		result := api.Build(options)
		if len(result.Errors) != 0 || len(result.OutputFiles) != 1 {
			log.Fatalf("could not bundle %s", entry)
		}
		data := result.OutputFiles[0].Contents
		// These pages need only their own bundle. The home page, state and
		// the worker must still resolve under the same revision.
		if entry == "results.js" || entry == "privacy.js" {
			data = append([]byte(web.StandaloneBundlePrefix), data...)
		}
		writeHashed(entry, data)
	}

	// Snapshot unbundled scripts, fonts and images alongside their hashes so
	// later source edits can't change the embedded bytes under a stale revision.
	err := fs.WalkDir(web.Assets, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || digests[name] != nil {
			return err
		}
		switch path.Ext(name) {
		case ".js", ".woff2", ".webp", ".svg":
			data, err := web.Assets.ReadFile(name)
			if err != nil {
				return err
			}
			writeHashed(name, data)
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	manifest, err := json.Marshal(digests)
	if err != nil {
		log.Fatal(err)
	}
	write("digests.json", manifest)

	// Compact both public styles and private theme sources. Keep site.css
	// intact so the server can expand its imports in cascade order.
	styles := api.Build(api.BuildOptions{
		EntryPoints:      []string{"web/*.css", "web/themes/*.css"},
		Outbase:          "web",
		Outdir:           out,
		MinifyWhitespace: true,
		LogLevel:         api.LogLevelWarning,
	})
	if len(styles.Errors) != 0 {
		log.Fatal("could not compact stylesheets")
	}
	dir, err := filepath.Abs(out)
	if err != nil {
		log.Fatal(err)
	}
	for _, file := range styles.OutputFiles {
		name, err := filepath.Rel(dir, file.Path)
		if err != nil {
			log.Fatal(err)
		}
		if name != "site.css" {
			write(name, file.Contents)
		}
	}

	// Downloading the original module graph would defeat bundling. Only
	// preload the one dependency still imported by the home page.
	for _, name := range []string{"index.html", "results.html", "privacy.html"} {
		page, err := os.ReadFile(filepath.Join("web", name))
		if err != nil {
			log.Fatal(err)
		}
		var html bytes.Buffer
		for line := range bytes.Lines(page) {
			if bytes.Contains(line, []byte(`rel="modulepreload"`)) && !bytes.Contains(line, []byte(`href="/state.js"`)) {
				continue
			}
			// Retain line breaks between inline elements.
			html.Write(bytes.TrimLeft(line, " \t"))
		}
		write(name, html.Bytes())
	}

	overlay, err := json.Marshal(map[string]any{"Replace": files})
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "overlay.json"), overlay, 0644); err != nil {
		log.Fatal(err)
	}
}
