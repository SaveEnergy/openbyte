// Command build-web prepares a Go embed overlay for release binaries.
// Leave web/ untouched so development and ordinary Go builds always use source.
package main

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/saveenergy/openbyte/web"
)

const out = "bin/web"

func main() {
	if err := os.MkdirAll(filepath.Join(out, "themes"), 0755); err != nil {
		log.Fatal(err)
	}
	files := make(map[string]string)
	write := func(name string, data []byte) {
		target := filepath.Join(out, name)
		if err := os.WriteFile(target, data, 0644); err != nil {
			log.Fatal(err)
		}
		files[filepath.Join("web", name)] = target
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
		if entry == "openbyte.js" {
			options.External = []string{"./state.js"}
		}
		// Exclude the other page's translations at build time. Direct imports
		// have no catalog selection and keep every key for development.
		switch entry {
		case "openbyte.js", "results.js":
			options.Define = map[string]string{"import.meta.catalog": `"measurements"`}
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
		write(entry, data)
	}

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
