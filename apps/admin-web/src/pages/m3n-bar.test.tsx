// The filter bar that does not move, "More filters", the custom time range and the phone's panel (docs/plan/M3n-plan.md 2.3–2.5).
import { act, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Schemas } from "../api/client";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { renderPage } from "../test/render";
import { fakeServer, session } from "../test/server";
import { useT } from "../i18n";
import { AuditPage, rangeText } from "./audit/AuditPage";

const superAdmin = session(["audit:read", "audit:export", "admin:manage"], ["super_admin"]);
const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});
afterEach(() => {
  vi.unstubAllGlobals();
});

function entry(): Schemas["AuditEntry"] {
  return { id: crypto.randomUUID(), occurred_at: "2026-12-02T02:00:00Z", actor_type: "admin", actor_id: "0193a000-0000-7000-8000-00000000000a", actor_name: "nina", action: "user.disable", resource_type: "user", resource_id: "0193a000-0000-7000-8000-0000000000aa", result: "success", before: null, after: null, source_ip: "198.51.100.7", request_id: "0193a000-0000-7000-8000-0000000000bb" } as Schemas["AuditEntry"];
}

/** The bar's row as wide as given, as a browser would measure it; "Clear filters" 100px. */
function barWidth(width: number) {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private callback: ResizeObserverCallback) {}
      observe(el: Element) {
        Object.defineProperty(el.lastElementChild!, "offsetWidth", { configurable: true, value: 100 });
        this.callback([{ contentRect: { width } } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      disconnect() {}
    },
  );
}
function asPhone() {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: !query.includes("min-width"), media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
}
const box = (label: string) => screen.getByLabelText(label, { selector: "select" }).parentElement!;

describe("the filter bar on a wide screen", () => {
  it("keeps each filter's width whatever is picked, and a place for Clear filters while it is hidden", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /admins": () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    expect(box("Action")).toHaveClass("w-40", "shrink-0");
    expect(box("Result")).toHaveClass("w-35");
    expect(screen.getByLabelText("Action")).not.toHaveClass("field-sizing-content");
    // Hidden, but in its place.
    const hidden = screen.getByText("Clear filters").closest("[aria-hidden]")!;
    expect(hidden).toHaveClass("invisible");
    await ue.selectOptions(screen.getByLabelText("Action"), "user.disable");
    expect(box("Action")).toHaveClass("w-40");
    // The whole name on hover, when it does not fit.
    expect(screen.getByLabelText("Action")).toHaveAttribute("title", "Disable a user");
    expect(screen.getByRole("button", { name: "Clear filters" }).parentElement).not.toHaveClass("invisible");
  });

  it("moves the last filters not in force into More filters when the bar is narrow, keeps them there while its panel is open, and gives focus back", async () => {
    // All of it: 200 search, 4 × 160 and 140 for the filters, six 8px gaps, 100 for Clear filters: 1 128px.
    // At 1 000px, without Who and the kind of object, and with More filters (160): 960px.
    barWidth(1000);
    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /admins": () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: superAdmin, route: "/?result=failure" });
    await screen.findByRole("table", { name: "Audit log" });
    // The result is in force: it stays in view, and Who and the kind of object go.
    expect(screen.getByLabelText("Result")).toBeInTheDocument();
    const more = screen.getByRole("button", { name: "More filters (2)" });
    expect(screen.queryByLabelText("Who")).not.toBeInTheDocument();
    await ue.click(more);
    const panel = screen.getByRole("dialog", { name: "More filters" });
    expect(within(panel).getByLabelText("Kind of object")).toHaveFocus();
    // Changed in the panel, it applies at once, and the panel does not rearrange under the hand.
    await ue.selectOptions(within(panel).getByLabelText("Kind of object"), "user");
    expect(within(panel).getByLabelText("Kind of object")).toHaveValue("user");
    await ue.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "More filters" })).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /More filters/ })).toHaveFocus());
  });

  it("keeps the time in view however narrow the bar, since its custom range opens under it", async () => {
    barWidth(500);
    fakeServer({ "GET /audit-logs": () => page([entry()]), "GET /admins": () => ({ body: { items: [] } }) });
    renderPage(<AuditPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    expect(screen.getByLabelText("Time")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "More filters (4)" })).toBeInTheDocument();
  });
});

describe("a custom time range", () => {
  it("asks for nothing until Apply, refuses an end before the start, and can be changed again", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])), "GET /admins": () => ({ body: { items: [] } }) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: superAdmin });
    await screen.findByRole("table", { name: "Audit log" });
    const count = asked.length;
    await ue.selectOptions(screen.getByLabelText("Time"), "custom");
    let panel = screen.getByRole("dialog", { name: "Custom time range" });
    expect(within(panel).getByLabelText("From")).toHaveFocus();
    // Nothing applies yet: the time filter still says what is in force.
    expect(screen.getByLabelText("Time")).toHaveValue("");
    const year = new Date().getFullYear();
    await ue.type(within(panel).getByLabelText("From"), `${year}-12-03T00:00`);
    await ue.type(within(panel).getByLabelText("Until"), `${year}-12-01T00:00`);
    await act(() => new Promise((r) => setTimeout(r, 400)));
    expect(asked.length).toBe(count);
    await ue.click(within(panel).getByRole("button", { name: "Apply" }));
    expect(within(panel).getByText("The end is before the start.")).toBeInTheDocument();
    expect(asked.length).toBe(count);
    await ue.clear(within(panel).getByLabelText("Until"));
    // Changing a time takes the error away.
    expect(within(panel).queryByText("The end is before the start.")).not.toBeInTheDocument();
    await ue.type(within(panel).getByLabelText("Until"), `${year}-12-04T18:00`);
    await ue.click(within(panel).getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ from: new Date(`${year}-12-03T00:00`).toISOString(), to: new Date(`${year}-12-04T18:00`).toISOString() }));
    expect(screen.getByRole("option", { name: "12-03 00:00 – 12-04 18:00", selected: true })).toBeInTheDocument();
    // Picked again, it opens with the range in force; Cancel changes nothing.
    await ue.selectOptions(screen.getByLabelText("Time"), "edit");
    panel = screen.getByRole("dialog", { name: "Custom time range" });
    expect(within(panel).getByLabelText("From")).toHaveValue(`${year}-12-03T00:00`);
    await ue.click(within(panel).getByRole("button", { name: "Cancel" }));
    expect(screen.getByLabelText("Time")).toHaveValue("custom");
  });
});

describe("a custom time range in words", () => {
  it("leaves the year out within this year, and says it otherwise", () => {
    const { result } = renderHook(() => useT());
    const t = result.current;
    const now = new Date("2026-06-01T12:00");
    const iso = (local: string) => new Date(local).toISOString();
    expect(rangeText(t, iso("2026-12-01T10:00"), iso("2026-12-03T18:00"), now)).toBe("12-01 10:00 – 12-03 18:00");
    expect(rangeText(t, iso("2025-12-30T00:00"), iso("2026-01-02T00:00"), now)).toBe("2025-12-30 00:00 – 2026-01-02 00:00");
    expect(rangeText(t, iso("2026-12-01T10:00"), "", now)).toBe("From 12-01 10:00");
    expect(rangeText(t, "", iso("2027-01-01T00:00"), now)).toBe("Until 2027-01-01 00:00");
  });
});

describe("the phone's filter panel", () => {
  it("clears only its own choices, applies them with Show results, in one write", async () => {
    asPhone();
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]), route: "/?result=failure&type=user" });
    await screen.findByRole("list", { name: "Audit log" });
    await ue.click(screen.getByRole("button", { name: "Filters (2)" }));
    const sheet = screen.getByRole("dialog", { name: "Filters" });
    await ue.click(within(sheet).getByRole("button", { name: "Clear filters" }));
    // Still open, the list as it was.
    expect(screen.getByRole("dialog", { name: "Filters" })).toBeInTheDocument();
    expect(asked[asked.length - 1]).toMatchObject({ result: "failure", resource_type: "user" });
    await ue.click(within(sheet).getByRole("radio", { name: "Today" }));
    const count = asked.length;
    await ue.click(within(sheet).getByRole("button", { name: "Show results" }));
    await waitFor(() => expect(asked.length).toBe(count + 1));
    expect(asked[asked.length - 1]).not.toHaveProperty("result");
    expect(asked[asked.length - 1]).not.toHaveProperty("resource_type");
    expect(asked[asked.length - 1]).toHaveProperty("from");
  });
});
