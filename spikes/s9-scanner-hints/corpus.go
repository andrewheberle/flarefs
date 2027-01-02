package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
)

// fill puts the harness's files in t: what an office has, which scanners
// and indexers treat differently by type, and one-use files for the probes.
func fill(t *tree) error {
	rnd := rand.New(rand.NewPCG(9, 704))
	noise := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rnd.Uint32())
		}
		return b
	}
	for i := range 12 {
		img := picture(rnd, i)
		var j bytes.Buffer
		if err := jpeg.Encode(&j, img, &jpeg.Options{Quality: 92}); err != nil {
			return err
		}
		t.add(fmt.Sprintf(`Pictures\photo-%02d.jpg`, i+1), j.Bytes())
		if i < 4 {
			var p bytes.Buffer
			if err := png.Encode(&p, img); err != nil {
				return err
			}
			t.add(fmt.Sprintf(`Pictures\drawing-%02d.png`, i+1), p.Bytes())
		}
	}
	for i := range 6 {
		words := fmt.Sprintf("FlareFS spike S9, document %d. The search word is s9word%02d.", i+1, i+1)
		docx, err := zipOf(docxParts(words))
		if err != nil {
			return err
		}
		xlsx, err := zipOf(xlsxParts(words))
		if err != nil {
			return err
		}
		t.add(fmt.Sprintf(`Documents\report-%02d.docx`, i+1), docx)
		t.add(fmt.Sprintf(`Documents\budget-%02d.xlsx`, i+1), xlsx)
		t.add(fmt.Sprintf(`Documents\notes-%02d.txt`, i+1), bytes.Repeat([]byte(words+"\r\n"), 4000))
		t.add(fmt.Sprintf(`Documents\leaflet-%02d.pdf`, i+1), pdf(words))
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	// Each differs, so that a scanner can't answer one from another.
	variant := func(n int) []byte { return append(bytes.Clone(exe), fmt.Sprintf("s9 variant %04d", n)...) }
	t.add(`Programs\tool.exe`, variant(0))
	t.add(`Programs\script.ps1`, []byte("Write-Host 'FlareFS spike S9'\r\n"))
	z, err := zipOf([][2]string{{"inside.txt", "FlareFS spike S9"}})
	if err != nil {
		return err
	}
	t.add(`Programs\archive.zip`, z)
	t.add(`Media\video-01.mp4`, noise(20<<20))
	t.add(`Media\backup-01.bin`, noise(20<<20))
	for i := range 20 {
		t.add(fmt.Sprintf(`Probe\probe-%02d.txt`, i+1), bytes.Repeat(fmt.Appendf(nil, "probe %02d\r\n", i+1), 100000))
		t.add(fmt.Sprintf(`Probe\probe-%02d.exe`, i+1), variant(i+1))
	}
	return nil
}

// picture is a gradient with some noise, different for each i.
func picture(rnd *rand.Rand, i int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := range 800 {
		for x := range 1200 {
			n := uint8(rnd.Uint32() % 24)
			img.Set(x, y, color.RGBA{uint8(x/5) + n, uint8(y/4) + n, uint8(i*20) + n, 255})
		}
	}
	return img
}

func zipOf(parts [][2]string) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		w, err := z.Create(p[0])
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(p[1])); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

const (
	xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	ctNS    = `xmlns="http://schemas.openxmlformats.org/package/2006/content-types"`
	relNS   = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
	docRel  = `http://schemas.openxmlformats.org/officeDocument/2006/relationships`
	types   = `<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>`
	office  = `application/vnd.openxmlformats-officedocument.`
)

func docxParts(words string) [][2]string {
	return [][2]string{
		{"[Content_Types].xml", xmlHead + `<Types ` + ctNS + `>` + types + `<Override PartName="/word/document.xml" ContentType="` + office + `wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", xmlHead + `<Relationships ` + relNS + `><Relationship Id="rId1" Type="` + docRel + `/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", xmlHead + `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + words + `</w:t></w:r></w:p></w:body></w:document>`},
	}
}

func xlsxParts(words string) [][2]string {
	return [][2]string{
		{"[Content_Types].xml", xmlHead + `<Types ` + ctNS + `>` + types + `<Override PartName="/xl/workbook.xml" ContentType="` + office + `spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="` + office + `spreadsheetml.worksheet+xml"/></Types>`},
		{"_rels/.rels", xmlHead + `<Relationships ` + relNS + `><Relationship Id="rId1" Type="` + docRel + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", xmlHead + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="` + docRel + `"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships ` + relNS + `><Relationship Id="rId1" Type="` + docRel + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", xmlHead + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>` + words + `</t></is></c><c r="B1"><v>704</v></c></row></sheetData></worksheet>`},
	}
}

func pdf(words string) []byte {
	var b bytes.Buffer
	text := "BT /F1 14 Tf 40 780 Td (" + words + ") Tj ET"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	b.WriteString("%PDF-1.4\n")
	var at []int
	for i, o := range objs {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}
