// What the inventory treats as the same file, and what it doesn't. Each case
// is one a real round trip in this spike produced.
//
//   node --test lib/
import { test } from "node:test";
import assert from "node:assert/strict";
import { strToU8, zipSync } from "fflate";
import { compare, inventory } from "./ooxml.mjs";

const W = 'xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"';
const S = 'xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"';
const R = 'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"';

function docx(body, styles = "") {
  return zipSync({
    "word/document.xml": strToU8(`<w:document ${W}><w:body>${body}</w:body></w:document>`),
    "word/styles.xml": strToU8(`<w:styles ${W}>${styles}</w:styles>`),
  });
}

function xlsx(sheet) {
  return zipSync({
    "xl/workbook.xml": strToU8(`<workbook ${S} ${R}><sheets><sheet name="CF" sheetId="1" r:id="rId1"/></sheets></workbook>`),
    "xl/_rels/workbook.xml.rels": strToU8(
      '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">' +
        '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>' +
        "</Relationships>",
    ),
    "xl/worksheets/sheet1.xml": strToU8(`<worksheet ${S}><sheetData/>${sheet}</worksheet>`),
  });
}

const same = (a, b, ext, feature) => compare(inventory(a, ext)[feature], inventory(b, ext)[feature]).result;

test("a style keeps its name when an editor renumbers its id", () => {
  const before = docx(
    '<w:p><w:pPr><w:pStyle w:val="berschrift1"/></w:pPr></w:p>',
    '<w:style w:styleId="berschrift1"><w:name w:val="heading 1"/></w:style>',
  );
  const after = docx('<w:p><w:pPr><w:pStyle w:val="665"/></w:pPr></w:p>', '<w:style w:styleId="665"><w:name w:val="Heading 1"/></w:style>');
  assert.equal(same(before, after, "docx", "styles"), "kept");
});

test("a paragraph that changes style is a change", () => {
  const before = docx('<w:p><w:pPr><w:pStyle w:val="H1"/></w:pPr></w:p>', '<w:style w:styleId="H1"><w:name w:val="heading 1"/></w:style>');
  const after = docx('<w:p><w:pPr><w:pStyle w:val="H2"/></w:pPr></w:p>', '<w:style w:styleId="H2"><w:name w:val="heading 2"/></w:style>');
  assert.equal(same(before, after, "docx", "styles"), "changed");
});

test("typing that splits a bold run keeps its formatting", () => {
  const before = docx('<w:p><w:r><w:rPr><w:b/><w:color w:val="0000FF"/></w:rPr><w:t>bold</w:t></w:r></w:p>');
  const after = docx(
    '<w:p><w:r><w:rPr><w:b/><w:color w:val="0000ff"/></w:rPr><w:t>bo</w:t></w:r><w:r><w:rPr><w:b/><w:color w:val="0000ff"/></w:rPr><w:t>ld</w:t></w:r></w:p>',
  );
  assert.equal(same(before, after, "docx", "direct formatting"), "kept");
});

test("formatting that goes away is a change", () => {
  const before = docx('<w:p><w:r><w:rPr><w:u w:val="single"/></w:rPr><w:t>x</w:t></w:r></w:p>');
  const after = docx("<w:p><w:r><w:t>x</w:t></w:r></w:p>");
  assert.equal(same(before, after, "docx", "direct formatting"), "changed");
});

test("conditional formatting in Excel 2010's form is the same rule", () => {
  const before = xlsx(
    '<conditionalFormatting sqref="A1:A8"><cfRule type="cellIs" priority="1" operator="greaterThan"><formula>3</formula></cfRule></conditionalFormatting>',
  );
  const after = xlsx(
    '<extLst><ext uri="{78C0D931-6437-407d-A8EE-F0AAD7539E65}" xmlns:x14="http://schemas.microsoft.com/office/spreadsheetml/2009/9/main">' +
      '<x14:conditionalFormattings><x14:conditionalFormatting xmlns:xm="http://schemas.microsoft.com/office/excel/2006/main">' +
      '<x14:cfRule type="cellIs" priority="1" operator="greaterThan"><xm:f>3</xm:f></x14:cfRule><xm:sqref>A1:A8</xm:sqref>' +
      "</x14:conditionalFormatting></x14:conditionalFormattings></ext></extLst>",
  );
  assert.equal(same(before, after, "xlsx", "conditional formatting"), "kept");
});

test("conditional formatting that goes is lost", () => {
  const before = xlsx(
    '<conditionalFormatting sqref="A1"><cfRule type="cellIs" priority="1" operator="lessThan"><formula>0</formula></cfRule></conditionalFormatting>',
  );
  assert.equal(same(before, xlsx(""), "xlsx", "conditional formatting"), "lost");
});

test("a lost privacy setting is lost", () => {
  const withSettings = (s) =>
    zipSync({
      "word/document.xml": strToU8(`<w:document ${W}><w:body><w:p/></w:body></w:document>`),
      "word/settings.xml": strToU8(`<w:settings ${W}>${s}</w:settings>`),
    });
  assert.equal(same(withSettings("<w:removePersonalInformation/>"), withSettings(""), "docx", "privacy settings"), "lost");
  assert.equal(same(withSettings('<w:removePersonalInformation w:val="false"/>'), withSettings(""), "docx", "privacy settings"), "-");
});
