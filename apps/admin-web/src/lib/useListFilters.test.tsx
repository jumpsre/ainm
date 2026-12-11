// The filters of a list, kept in the address (docs/plan/M3n-plan.md 2.1).
import { act, fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect } from "react";
import { Link, useLocation, useNavigationType } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { renderWithApp } from "../test/render";
import { SETTLE_MS, UUID, useListFilters, type FilterSpec } from "./useListFilters";

const ID = "0193a000-0000-7000-8000-0000000000aa";
const SPECS = {
  status: { kind: "choice", options: ["active", "disabled"] },
  node: { kind: "id" },
  q: { kind: "text" },
  id: { kind: "text", valid: (v: string) => UUID.test(v) },
  from: { kind: "time", count: false },
} satisfies Record<string, FilterSpec>;

/** Every address the page had, and how it got there. */
const visits: Array<{ search: string; type: string }> = [];

function Probe() {
  const location = useLocation();
  const type = useNavigationType();
  useEffect(() => {
    visits.push({ search: location.search, type });
  }, [location, type]);
  return null;
}

function Page() {
  const f = useListFilters(SPECS);
  return (
    <>
      <Probe />
      <p data-testid="applied">{JSON.stringify(f.applied)}</p>
      <p data-testid="count">{f.activeCount}</p>
      <button onClick={() => f.set("status", "active")}>active</button>
      <button onClick={() => f.setMany({ status: "disabled", node: ID, q: "ada" })}>many</button>
      <button onClick={() => f.clear()}>clear</button>
      <Link to="/list">menu</Link>
      <input aria-label="q" value={f.values.q} onChange={(e) => f.set("q", e.target.value)} {...f.bind("q")} />
      <input aria-label="id" value={f.values.id} onChange={(e) => f.set("id", e.target.value)} {...f.bind("id")} />
      {f.invalid("id") ? <p role="alert">bad id</p> : null}
    </>
  );
}

const applied = () => JSON.parse(screen.getByTestId("applied").textContent!) as Record<string, string>;
const open = (route: string) => {
  visits.length = 0;
  return renderWithApp(<Page />, route);
};
const wait = (ms: number) => act(() => new Promise((r) => setTimeout(r, ms)));

describe("useListFilters", () => {
  it("reads the address, drops what a filter cannot take but text, keeps other parameters, and puts the filters first in order", async () => {
    open(`/list?tab=2&status=bogus&node=${ID}&from=2026-12-01T00:00:00.000Z&id=nope&q=ada`);
    // A node is taken by the form of its ID alone: its options need not have loaded.
    expect(applied()).toEqual({ status: "", node: ID, q: "ada", id: "", from: "2026-12-01T00:00:00.000Z" });
    // The ends of a time range do not count; the text that is not valid neither.
    expect(screen.getByTestId("count")).toHaveTextContent("2");
    // Text goes back into its box, with its error, and stays in the address: it is not dropped silently.
    expect(screen.getByLabelText("id")).toHaveValue("nope");
    expect(screen.getByRole("alert")).toHaveTextContent("bad id");
    await wait(0);
    expect(visits[visits.length - 1]).toEqual({ search: `?node=${ID}&q=ada&id=nope&from=2026-12-01T00%3A00%3A00.000Z&tab=2`, type: "REPLACE" });
  });

  it("writes by replacing the history entry, several filters in one write, and leaves no ? when cleared", async () => {
    const ue = userEvent.setup();
    open("/list");
    await ue.click(screen.getByRole("button", { name: "active" }));
    expect(visits[visits.length - 1]).toEqual({ search: "?status=active", type: "REPLACE" });
    const before = visits.length;
    await ue.click(screen.getByRole("button", { name: "many" }));
    expect(visits.length).toBe(before + 1);
    expect(visits[visits.length - 1]!.search).toBe(`?status=disabled&node=${ID}&q=ada`);
    expect(screen.getByLabelText("q")).toHaveValue("ada");
    await ue.click(screen.getByRole("button", { name: "clear" }));
    expect(visits[visits.length - 1]).toEqual({ search: "", type: "REPLACE" });
    expect(screen.getByLabelText("q")).toHaveValue("");
  });

  it("applies text once typing pauses, in one write", async () => {
    const ue = userEvent.setup();
    open("/list");
    await ue.type(screen.getByLabelText("q"), "ada lovelace");
    expect(applied().q).toBe("");
    await wait(SETTLE_MS + 50);
    expect(applied().q).toBe("ada lovelace");
    expect(visits.filter((v) => v.search.includes("q=")).length).toBe(1);
    // What was typed stays as typed, the space included.
    expect(screen.getByLabelText("q")).toHaveValue("ada lovelace");
  });

  it("does not start the pause while an input method composes", async () => {
    open("/list");
    const box = screen.getByLabelText("q");
    fireEvent.compositionStart(box);
    fireEvent.change(box, { target: { value: "张" } });
    await wait(SETTLE_MS + 50);
    expect(applied().q).toBe("");
    fireEvent.change(box, { target: { value: "张三" } });
    fireEvent.compositionEnd(box, { data: "张三" });
    await wait(SETTLE_MS + 50);
    expect(applied().q).toBe("张三");
  });

  it("keeps the last valid value while what is typed is not one, and says so only once typing pauses or the box is left", async () => {
    const ue = userEvent.setup();
    open(`/list?id=${ID}`);
    const box = screen.getByLabelText("id");
    await ue.type(box, "{Backspace}");
    // Not yet: typing has not paused.
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await wait(SETTLE_MS + 50);
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(applied().id).toBe(ID);
    await ue.type(box, "a");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await ue.clear(box);
    await ue.type(box, "x");
    // Leaving the box says it at once.
    await ue.tab();
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(applied().id).toBe(ID);
  });

  it("follows the address when it changes from elsewhere, such as a fresh visit from the menu", async () => {
    const ue = userEvent.setup();
    open("/list?q=ada&status=active");
    expect(screen.getByLabelText("q")).toHaveValue("ada");
    await ue.click(screen.getByRole("link", { name: "menu" }));
    expect(applied()).toMatchObject({ q: "", status: "" });
    expect(screen.getByLabelText("q")).toHaveValue("");
  });

  it("empties a box whose text never applied when the page is opened again from the menu", async () => {
    const ue = userEvent.setup();
    open("/list");
    await ue.type(screen.getByLabelText("id"), "nope");
    await ue.tab();
    expect(screen.getByRole("alert")).toBeInTheDocument();
    await ue.click(screen.getByRole("link", { name: "menu" }));
    expect(screen.getByLabelText("id")).toHaveValue("");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
