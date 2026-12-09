import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useLangStore } from "../../i18n";
import { RowActions, SyncedNote, type RowAction } from "./RowActions";

beforeEach(() => useLangStore.setState({ choice: "en" }));

const act = (label: string, extra: Partial<RowAction> = {}): RowAction => ({ label, name: `${label} 192.0.2.1`, onSelect: vi.fn(), ...extra });

describe("RowActions (10-ui-ux 4.2.1)", () => {
  it("shows up to two actions side by side, and no More menu", () => {
    render(<RowActions subject="192.0.2.1" actions={[act("Edit"), act("Delete", { danger: true })]} />);
    // Shown from the md width up: their box is hidden below it.
    expect(screen.getByRole("button", { name: "Edit 192.0.2.1" }).parentElement).toHaveClass("hidden", "md:flex");
    expect(screen.getByRole("button", { name: "Delete 192.0.2.1" })).toHaveClass("text-(--color-danger)");
    expect(screen.queryByRole("button", { name: "More actions: 192.0.2.1" })).not.toBeInTheDocument();
  });

  it("with more than two, shows the first and puts the rest under More, the dangerous ones last after a line", async () => {
    const user = userEvent.setup();
    const remove = act("Delete", { danger: true });
    render(<RowActions subject="192.0.2.1" actions={[act("Edit"), remove, act("History")]} />);
    expect(screen.getByRole("button", { name: "Edit 192.0.2.1" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "History 192.0.2.1" })).not.toBeInTheDocument();
    const more = screen.getByRole("button", { name: "More actions: 192.0.2.1" });
    expect(more).toHaveTextContent("More");
    // The More menu is for the md width and up, with the button beside it.
    expect(more.parentElement!.parentElement).toHaveClass("hidden", "md:flex");
    await user.click(more);
    const menu = screen.getByRole("menu");
    expect(within(menu).getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["History", "Delete"]);
    expect(within(menu).getByRole("separator")).toBeInTheDocument();
    await user.click(within(menu).getByRole("menuitem", { name: "Delete 192.0.2.1" }));
    expect(remove.onSelect).toHaveBeenCalledOnce();
  });

  it("on a phone puts every action in one Actions menu", async () => {
    const user = userEvent.setup();
    render(<RowActions subject="192.0.2.1" actions={[act("Edit"), act("Delete", { danger: true })]} />);
    const all = screen.getByRole("button", { name: "Actions: 192.0.2.1" });
    // Only the icon is shown, in a 44px square: the row's width is left to its content.
    expect(all).toHaveTextContent("");
    expect(all).toHaveClass("min-h-11", "min-w-11");
    expect(all.parentElement).toHaveClass("md:hidden");
    await user.click(all);
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Edit", "Delete"]);
  });

  it("keeps a reason for an unusable action with it, in the row and in the menu", async () => {
    const user = userEvent.setup();
    const reason = "Your role can view this but not change it.";
    render(<RowActions subject="192.0.2.1" actions={[act("Edit", { disabledReason: reason }), act("History"), act("Delete", { danger: true, disabledReason: reason })]} />);
    expect(screen.getByRole("button", { name: "Edit 192.0.2.1" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "More actions: 192.0.2.1" }));
    expect(screen.getByRole("menuitem", { name: "Delete 192.0.2.1" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("menuitem", { name: "Delete 192.0.2.1" })).toHaveAccessibleDescription(reason);
    expect(screen.getByRole("menuitem", { name: "History 192.0.2.1" })).not.toHaveAttribute("aria-disabled");
  });
});

describe("SyncedNote", () => {
  it("says Read-only, and where the record is changed as its description and tooltip", () => {
    render(<SyncedNote />);
    const note = screen.getByText("Read-only");
    expect(note).toHaveAccessibleDescription("Synced from 3x-ui; change it in the panel");
    expect(note.parentElement).toHaveAttribute("title", "Synced from 3x-ui; change it in the panel");
  });
});
