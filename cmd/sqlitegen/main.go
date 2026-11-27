// Command sqlitegen generates Go bindings for sqlite3.h using purego.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"

	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
	"bnema.dev/purego-sqlite/internal/bindgen/emit"
)

func main() {
	header := flag.String("header", os.Getenv(headerEnv), headerHelp)
	outputDir := flag.String("output-dir", ".", "project root directory")
	flag.Parse()

	log.SetFlags(0)
	log.SetPrefix(emitConfig.GeneratorName + ": ")

	if err := run(*header, *outputDir); err != nil {
		log.Fatal(err)
	}
}

func run(header, outDir string) error {
	data := defaultHeader
	if header != "" {
		var err error
		data, err = os.ReadFile(header)
		if err != nil {
			return fmt.Errorf("read header %s: %w", header, err)
		}
	}
	hdr := cparse.Parse(data, parseConfig)
	log.Printf("parsed %d functions, %d defines", len(hdr.Functions), len(hdr.Defines))
	for _, d := range hdr.Unsupported {
		log.Printf("header:%d: %s: %s", d.Line, d.Reason, d.Text)
	}

	cfg := emitConfig
	cfg.AllowMissingOverrides = !bytes.Equal(data, defaultHeader)
	if err := emit.Generate(outDir, hdr.Header, cfg, log.Printf); err != nil {
		return err
	}
	log.Println("done")
	return nil
}
