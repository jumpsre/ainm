// The details of one record slide in from the right; the phone's menu stays on the left (docs/plan/M3m-plan.md 2).
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import type { Schemas } from "../api/client";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { renderPage } from "../test/render";
import { fakeServer, session } from "../test/server";
import { AuditPage } from "./audit/AuditPage";

const page = <T,>(items: T[]) => ({ body: { items, next_cursor: null } });

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

function entry(): Schemas["AuditEntry"] {
  return { id: crypto.randomUUID(), occurred_at: "2026-12-02T02:00:00Z", actor_type: "admin", actor_id: "0193a000-0000-7000-8000-00000000000a", actor_name: "nina", action: "user.disable", resource_type: "user", resource_id: "0193a000-0000-7000-8000-0000000000aa", result: "success", before: null, after: null, source_ip: "198.51.100.7", request_id: "0193a000-0000-7000-8000-0000000000bb" } as Schemas["AuditEntry"];
}

describe("the details drawer", () => {
  it("opens on the right, 480px wide at most, and gives focus back to its button when closed by Escape or its close button", async () => {
    fakeServer({ "GET /audit-logs": () => page([entry()]) });
    const ue = userEvent.setup();
    renderPage(<AuditPage />, { session: session(["audit:read"], ["auditor"]) });
    await screen.findByRole("table", { name: "Audit log" });
    const opener = screen.getByRole("button", { name: "Details of Disable a user" });

    await ue.click(opener);
    const drawer = screen.getByRole("dialog", { name: "Details" });
    expect(drawer).toHaveAttribute("data-side", "right");
    expect(drawer).toHaveClass("w-120", "max-w-full", "h-full", "drawer-from-right");
    expect(screen.getByTestId("dialog-veil")).toHaveClass("justify-end");
    await ue.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(opener).toHaveFocus();

    await ue.click(opener);
    await ue.click(within(screen.getByRole("dialog", { name: "Details" })).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(opener).toHaveFocus();
  });
});
