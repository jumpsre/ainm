import { describe, expect, it } from "vitest";
import { MAX_IMPORT_ROWS, parseIpImport } from "../pages/ips/importRows";
import { parseCsv } from "./csv";

describe("comma-separated text", () => {
  it("splits lines into trimmed cells, and leaves empty lines out but keeps their numbering", () => {
    expect(parseCsv("a, b ,c\r\n\r\n d,,\n")).toEqual([
      { line: 1, cells: ["a", "b", "c"] },
      { line: 3, cells: ["d", "", ""] },
    ]);
    expect(parseCsv("")).toEqual([]);
    expect(parseCsv("﻿a,b")).toEqual([{ line: 1, cells: ["a", "b"] }]);
  });

  it("a quoted cell holds commas, line breaks and doubled quotes", () => {
    expect(parseCsv('1.1.1.1,"Los Angeles, CA","say ""hi""\nthere"\n2.2.2.2')).toEqual([
      { line: 1, cells: ["1.1.1.1", "Los Angeles, CA", 'say "hi"\nthere'] },
      { line: 3, cells: ["2.2.2.2"] },
    ]);
  });
});

describe("reading IP resources to import", () => {
  it("reads the columns in the fixed order when there is no header", () => {
    const { rows, problem } = parseIpImport("203.0.113.10,US West 01,us,California,Los Angeles,64500,Example Net,Residential,first\n203.0.113.11");
    expect(problem).toBeUndefined();
    expect(rows).toEqual([
      { line: 1, address: "203.0.113.10", item: { address: "203.0.113.10", label: "US West 01", country: "US", region: "California", city: "Los Angeles", asn: 64500, isp: "Example Net", ip_type: "residential", note: "first" } },
      { line: 2, address: "203.0.113.11", item: { address: "203.0.113.11" } },
    ]);
  });

  it("a header line names the columns in any order, and an unknown column stops everything", () => {
    expect(parseIpImport("address,city,label\n203.0.113.10,Tokyo,JP 01").rows).toEqual([{ line: 2, address: "203.0.113.10", item: { address: "203.0.113.10", city: "Tokyo", label: "JP 01" } }]);
    expect(parseIpImport("address,password\n203.0.113.10,x")).toEqual({ rows: [], problem: { key: "ipImport.problem.column", params: { name: "password" } } });
  });

  it("says what is wrong with a row it cannot read, and still reads the others", () => {
    const { rows } = parseIpImport(["203.0.113.10,,,,,abc", "203.0.113.11,,,,,,,satellite", "203.0.113.12,,USA", ",no address", "203.0.113.13,a,US,b,c,1,d,other,e,extra", "203.0.113.14"].join("\n"));
    expect(rows.map((r) => r.problem?.key ?? "ok")).toEqual(["ips.asn.invalid", "ipImport.problem.type", "ips.country.invalid", "ipImport.problem.address", "ipImport.problem.cells", "ok"]);
    expect(rows.filter((r) => r.item)).toHaveLength(1);
  });

  it("refuses more rows than one import takes", () => {
    const text = Array.from({ length: MAX_IMPORT_ROWS + 1 }, (_, i) => `10.0.${Math.floor(i / 250)}.${i % 250}`).join("\n");
    expect(parseIpImport(text)).toEqual({ rows: [], problem: { key: "ipImport.problem.tooMany", params: { max: "1000" } } });
    expect(parseIpImport(text.slice(0, text.lastIndexOf("\n"))).rows).toHaveLength(MAX_IMPORT_ROWS);
  });
});
