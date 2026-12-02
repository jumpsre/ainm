import { describe, expect, it } from "vitest";
import { MAX_QUOTA_GIB, bytesToGib, dateInputToIso, formatBytes, formatDate, formatDateTime, gibToBytes, isoToDateInput } from "./format";

describe("formatting", () => {
  it("dates follow the language, and nothing is a dash", () => {
    expect(formatDate("en", "2027-06-30T23:59:59Z")).toMatch(/2027/);
    expect(formatDate("zh", "2027-06-30T23:59:59Z")).toMatch(/2027年/);
    expect(formatDateTime("en", "2026-12-02T02:24:00Z")).toMatch(/2026/);
    // An expiry is a day in UTC: the same day the date input shows, in any time zone.
    expect(formatDate("en", "2027-06-30T23:59:59Z")).toBe("Jun 30, 2027");
    expect(formatDate("en", "2027-06-30T00:00:01Z")).toBe("Jun 30, 2027");
    for (const empty of [null, undefined, "", "not a date"]) {
      expect(formatDate("en", empty)).toBe("—");
      expect(formatDateTime("zh", empty)).toBe("—");
    }
  });

  it("bytes use binary units", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1023)).toBe("1023 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(10 * 1024 ** 3)).toBe("10.0 GB");
    expect(formatBytes(null)).toBe("—");
  });

  it("date inputs mean the end of that day, and round-trip", () => {
    expect(dateInputToIso("2027-01-31")).toBe("2027-01-31T23:59:59Z");
    expect(dateInputToIso("")).toBeNull();
    expect(isoToDateInput("2027-01-31T23:59:59Z")).toBe("2027-01-31");
    expect(isoToDateInput(null)).toBe("");
  });

  it("quota in GB converts to bytes and back; empty means no quota", () => {
    expect(gibToBytes("1.5")).toBe(1610612736);
    expect(gibToBytes("0")).toBe(0);
    expect(gibToBytes("")).toBeNull();
    expect(gibToBytes("-1")).toBeNull();
    expect(gibToBytes("abc")).toBeNull();
    // Only a plain decimal number: no exponents, hex or signs, and not beyond the limit.
    for (const odd of ["1e3", "0x10", "+5", " 1 2", "1.", ".5", "Infinity"]) expect(gibToBytes(odd), odd).toBeNull();
    expect(gibToBytes(String(MAX_QUOTA_GIB))).toBe(MAX_QUOTA_GIB * 1024 ** 3);
    expect(gibToBytes(String(MAX_QUOTA_GIB + 1))).toBeNull();
    expect(gibToBytes(" 2 ")).toBe(2 * 1024 ** 3);
    expect(bytesToGib(1610612736)).toBe("1.5");
    expect(bytesToGib(null)).toBe("");
  });
});
