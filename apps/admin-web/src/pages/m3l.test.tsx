// The audit log searched by an object's ID or a request's (docs/plan/M3l-plan.md 2.4).
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Schemas } from "../api/client";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { renderPage } from "../test/render";
import { fakeServer, session } from "../test/server";
import { AuditPage } from "./audit/AuditPage";

const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });
const REQUEST = "0193a000-0000-7000-8000-0000000000bb";
const OBJECT = "0193a000-0000-7000-8000-0000000000aa";

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});
afterEach(() => {
  vi.unstubAllGlobals();
});

/** A phone: every width query below 768px is false. */
function asPhone() {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: !query.includes("min-width"), media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
}

function entry(over: Partial<Schemas["AuditEntry"]> = {}): Schemas["AuditEntry"] {
  return { id: crypto.randomUUID(), occurred_at: "2026-12-02T02:00:00Z", actor_type: "admin", actor_id: "0193a000-0000-7000-8000-00000000000a", actor_name: "nina", action: "user.disable", resource_type: "user", resource_id: OBJECT, result: "success", before: null, after: null, source_ip: "198.51.100.7", request_id: REQUEST, ...over } as Schemas["AuditEntry"];
}

describe("searching the audit log by ID", () => {
  it("sends the ID typed as object_or_request_id, in any letter case, and says the export does not take it", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read", "audit:export"], ["auditor"]) });
    await screen.findByRole("table", { name: "Audit log" });
    const box = screen.getByRole("searchbox", { name: "Object or request ID" });
    expect(box).toHaveAttribute("placeholder", "Object or request ID");
    // What the export takes is said before it runs (docs/plan/M3n-plan.md 2.6).
    await ue.click(screen.getByRole("button", { name: "Export CSV" }));
    expect(within(screen.getByRole("dialog", { name: "Export the audit log" })).getByText(/The export contains the records in the chosen time range/)).toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Cancel" }));
    await ue.type(box, REQUEST.toUpperCase());
    await waitFor(() => expect(asked[asked.length - 1]).toEqual({ object_or_request_id: REQUEST.toUpperCase(), page_size: "20" }));
    expect(asked.some((q) => "resource_id" in q)).toBe(false);
    await ue.click(screen.getByRole("button", { name: "Export CSV" }));
    expect(within(screen.getByRole("dialog", { name: "Export the audit log" })).getByText(`Not applied to the export: Object or request ID: ${REQUEST.toUpperCase().slice(0, 8)}….`)).toBeInTheDocument();
  });

  it("lists every entry of the request from the details, whatever the other filters were, and closes them", async () => {
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    await screen.findByRole("table", { name: "Audit log" });
    await ue.selectOptions(screen.getByLabelText("Result"), "failure");
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ result: "failure" }));
    await ue.click(screen.getByRole("button", { name: "Details of Disable a user" }));
    const drawer = screen.getByRole("dialog", { name: "Details" });
    expect(within(drawer).getByText(REQUEST)).toBeInTheDocument();
    // Each ID has its own copy button, named by what it copies.
    expect(within(drawer).getByRole("button", { name: "Copy Request ID" })).toBeInTheDocument();
    expect(within(drawer).getByRole("button", { name: "Copy Object ID" })).toBeInTheDocument();
    await ue.click(within(drawer).getByRole("button", { name: "Show every entry of this request" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Details" })).not.toBeInTheDocument());
    expect(screen.getByRole("searchbox", { name: "Object or request ID" })).toHaveValue(REQUEST);
    expect(screen.getByLabelText("Result")).toHaveValue("");
    await waitFor(() => expect(asked[asked.length - 1]).toEqual({ object_or_request_id: REQUEST, page_size: "20" }));
  });

  it("on a phone, says an ID is malformed as it is typed in the panel, and names a valid one in its tag by its start", async () => {
    asPhone();
    const asked: Record<string, string>[] = [];
    fakeServer({ "GET /audit-logs": (_b, { url }) => (asked.push(Object.fromEntries(url.searchParams)), page([entry()])) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    await screen.findByRole("list", { name: "Audit log" });
    await ue.click(screen.getByRole("button", { name: "Filters" }));
    const sheet = screen.getByRole("dialog", { name: "Filters" });
    const field = within(sheet).getByLabelText("Object or request ID");
    await ue.type(field, "0193a000-zz");
    // Before "Show results": the field says what is wrong.
    // Once typing pauses (docs/plan/M3n-plan.md 2.5).
    await waitFor(() => expect(field).toHaveAttribute("aria-invalid", "true"));
    expect(within(sheet).getByText("An ID looks like 0193a000-0000-7000-8000-000000000001.")).toBeInTheDocument();
    await ue.clear(field);
    expect(field).not.toHaveAttribute("aria-invalid");
    await ue.type(field, REQUEST);
    expect(within(sheet).queryByText(/An ID looks like/)).not.toBeInTheDocument();
    await ue.click(within(sheet).getByRole("button", { name: "Show results" }));
    await waitFor(() => expect(asked[asked.length - 1]).toMatchObject({ object_or_request_id: REQUEST }), { timeout: 2000 });
    expect(screen.getByText("Object or request ID: 0193a000")).toBeInTheDocument();
    await ue.click(screen.getByRole("button", { name: "Remove the filter Object or request ID: 0193a000" }));
    await waitFor(() => expect("object_or_request_id" in asked[asked.length - 1]!).toBe(false), { timeout: 2000 });
  });
});
