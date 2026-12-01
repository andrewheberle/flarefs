// Command s3-samples prepares Office documents for the spike.
//
// With -seeds and -out it fills a folder with about 50 Office documents by
// copying the seed documents round-robin under varied names; preload the
// result with s3-server -preload. With -make-seeds it writes a minimal Word
// and Excel document to use as seeds when no real ones are to hand. Real
// documents, including a PowerPoint deck saved from PowerPoint, make better
// seeds because they have real thumbnails.
package main

import (
	"archive/zip"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	makeSeeds := flag.String("make-seeds", "", "write minimal seed.docx and seed.xlsx into this folder and exit")
	seeds := flag.String("seeds", "", "folder of seed .docx, .xlsx and .pptx documents")
	out := flag.String("out", "", "folder to fill with generated documents (created if missing)")
	count := flag.Int("count", 50, "number of documents to generate")
	flag.Parse()

	switch {
	case *makeSeeds != "":
		if err := writeSeeds(*makeSeeds); err != nil {
			log.Fatal(err)
		}
		log.Printf("wrote seed.docx and seed.xlsx to %s; add a .pptx saved from PowerPoint for PowerPoint coverage", *makeSeeds)
	case *seeds != "" && *out != "":
		n, err := generate(*seeds, *out, *count)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("wrote %d documents to %s", n, *out)
	default:
		flag.Usage()
		os.Exit(2)
	}
}

// subjects and qualifiers combine into varied, realistic names. Some include
// spaces, mixed case and non-ASCII characters on purpose.
var subjects = []string{
	"Budget", "Board minutes", "Q3 forecast", "Project plan", "Client list",
	"Staff roster", "Résumé", "Sales report", "Meeting notes", "Proposal",
	"Risk register", "Price list", "Onboarding checklist", "Invoice summary",
	"Strategy deck", "Training plan", "Asset register",
}

var qualifiers = []string{"2026", "draft", "FINAL", "v2", "branch", "review", "old"}

func generate(seedDir, outDir string, count int) (int, error) {
	entries, err := os.ReadDir(seedDir)
	if err != nil {
		return 0, err
	}
	var seeds []string
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".docx", ".xlsx", ".pptx":
			if !e.IsDir() && !strings.HasPrefix(e.Name(), "~$") {
				seeds = append(seeds, filepath.Join(seedDir, e.Name()))
			}
		}
	}
	if len(seeds) == 0 {
		return 0, fmt.Errorf("no .docx, .xlsx or .pptx seeds in %s", seedDir)
	}
	sort.Strings(seeds)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return 0, err
	}

	for i := 0; i < count; i++ {
		seed := seeds[i%len(seeds)]
		data, err := os.ReadFile(seed)
		if err != nil {
			return i, err
		}
		subject := subjects[i%len(subjects)]
		qualifier := qualifiers[(i/len(subjects))%len(qualifiers)]
		name := fmt.Sprintf("%s %s %02d%s", subject, qualifier, i+1, strings.ToLower(filepath.Ext(seed)))
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			return i, err
		}
	}
	return count, nil
}

func writeSeeds(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeZip(filepath.Join(dir, "seed.docx"), docxParts); err != nil {
		return err
	}
	return writeZip(filepath.Join(dir, "seed.xlsx"), xlsxParts)
}

func writeZip(path string, parts [][2]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, p := range parts {
		w, err := zw.Create(p[0])
		if err != nil {
			f.Close()
			return err
		}
		if _, err := w.Write([]byte(p[1])); err != nil {
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

// docxParts is the smallest valid Word document: one paragraph.
var docxParts = [][2]string{
	{"[Content_Types].xml", xmlHeader + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
		`</Types>`},
	{"_rels/.rels", xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
		`</Relationships>`},
	{"word/document.xml", xmlHeader + `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:body><w:p><w:r><w:t>FlareFS spike sample document.</w:t></w:r></w:p></w:body></w:document>`},
}

// xlsxParts is the smallest valid Excel workbook: one sheet, one cell.
var xlsxParts = [][2]string{
	{"[Content_Types].xml", xmlHeader + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
		`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
		`</Types>`},
	{"_rels/.rels", xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
		`</Relationships>`},
	{"xl/workbook.xml", xmlHeader + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
		`<sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`},
	{"xl/_rels/workbook.xml.rels", xmlHeader + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
		`</Relationships>`},
	{"xl/worksheets/sheet1.xml", xmlHeader + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
		`<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>FlareFS spike sample workbook.</t></is></c></row></sheetData></worksheet>`},
}
