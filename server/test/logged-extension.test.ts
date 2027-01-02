import { describe, expect, it } from "vitest";
import { loggedExtension } from "../src/volume/logged-name";

// The same table as the client's extTests, in
// client/internal/tracing/tracing_test.go, less its paths: the server is
// given a single name.
describe("loggedExtension", () => {
  it.each([
    { name: "report.docx", want: "*.docx" },
    { name: "Report.DOCX", want: "*.docx" },
    { name: "archive.tar.gz", want: "*.gz" },
    { name: "~$Report.docx", want: "*.docx" },
    { name: "Report.docx~RF1a2b3c.TMP", want: "*.tmp" },
    { name: "Dr. Smith payroll", want: "*" },
    { name: "Makefile (pc.corp.example's conflicted copy 2026-12-03 090507)", want: "*" },
    // A short part of a name can't be told from an extension.
    { name: "payroll.smith", want: "*.smith" },
    { name: "payroll.abcdefghij", want: "*.abcdefghij" },
    { name: "payroll.abcdefghijk", want: "*" },
    { name: "trailing.", want: "*" },
    { name: ".profile", want: "*" },
    { name: "", want: "*" },
    { name: "payroll.müller", want: "*" },
    { name: "Отчёт.Иванов", want: "*" },
    // The Kelvin sign lower-cases to an ASCII k.
    { name: "photo.\u212Adc", want: "*" },
    { name: "app.vbox-extpac\u212A", want: "*" },
    { name: "x.appinstaller", want: "*.appinstaller" },
    { name: "x.application", want: "*.application" },
    { name: "x.atomdeleted", want: "*.atomdeleted" },
    { name: "x.c++", want: "*.c++" },
    { name: "x.code-workspace", want: "*.code-workspace" },
    { name: "x.disposition-notification", want: "*.disposition-notification" },
    { name: "x.fe_launch", want: "*.fe_launch" },
    { name: "x.flatpakrepo", want: "*.flatpakrepo" },
    { name: "x.H++", want: "*.h++" },
    { name: "x.json-patch", want: "*.json-patch" },
    { name: "x.mp+", want: "*.mp+" },
    { name: "x.n-gage", want: "*.n-gage" },
    { name: "x.raw-disk-image", want: "*.raw-disk-image" },
    { name: "x.sfd-hdstx", want: "*.sfd-hdstx" },
    { name: "x.vbox-extpack", want: "*.vbox-extpack" },
    { name: "x.WebManifest", want: "*.webmanifest" },
    { name: "x.x_b", want: "*.x_b" },
    { name: "x.x_t", want: "*.x_t" },
    { name: "app.sqlite-wal", want: "*.sqlite-wal" },
    { name: "app.db-SHM", want: "*.db-shm" },
    { name: "app.db-journal", want: "*.db-journal" },
    { name: "Report.docx~", want: "*.docx~" },
    { name: ".~lock.Report.docx#", want: "*.docx#" },
    { name: "payroll.smith-wal", want: "*.smith-wal" },
    // A suffix after an ending that fails the first rule.
    { name: "payroll.abcdefghijk-wal", want: "*" },
    { name: "Dr. Smith payroll~", want: "*" },
    { name: "x.-journal", want: "*" },
    { name: "x.~", want: "*" },
    { name: "x.webmanifest~", want: "*" },
    // Two suffixes together.
    { name: "app.db-wal~", want: "*" },
    { name: "Report.docx~#", want: "*" },
    { name: "app.db-wal-shm", want: "*" },
    { name: "Report.docx~~", want: "*" },
  ])("gives $want for $name", ({ name, want }) => {
    expect(loggedExtension(name)).toBe(want);
  });
});
