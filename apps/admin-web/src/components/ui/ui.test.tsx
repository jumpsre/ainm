import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";
import { useLangStore } from "../../i18n";
import { Button, ConfirmDialog, Dialog, EmptyState, ErrorState, ForbiddenState, Menu, Pagination, SECRET_VISIBLE_MS, SecretField, Skeleton, Table, type MenuItem } from ".";

beforeEach(() => useLangStore.setState({ choice: "en" }));

describe("page states", () => {
  it("empty: says so and offers the first action", () => {
    render(<EmptyState title="No users yet" body="Create the first one." action={<Button>Create user</Button>} />);
    expect(screen.getByRole("heading", { name: "No users yet" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create user" })).toBeInTheDocument();
  });

  it("error: shows the message for the code, the request ID and a retry", async () => {
    const retry = vi.fn();
    render(<ErrorState error={new ApiError("SERVICE_UNAVAILABLE", 503, "req-42")} onRetry={retry} />);
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("The service is temporarily unavailable.");
    expect(alert).toHaveTextContent("Request ID: req-42");
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it("error: an unknown failure gets the general message and no request ID", () => {
    render(<ErrorState error={new Error("boom")} />);
    expect(screen.getByRole("alert")).toHaveTextContent("The server ran into a problem.");
    expect(screen.queryByText(/Request ID/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("forbidden and loading", () => {
    render(
      <>
        <ForbiddenState />
        <Skeleton rows={3} />
      </>,
    );
    expect(screen.getByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "Loading…" }).children).toHaveLength(3);
  });
});

describe("Button", () => {
  it("is disabled with its reason when one is given", () => {
    render(<Button disabledReason="You need the user:write permission.">Disable user</Button>);
    const button = screen.getByRole("button", { name: "Disable user" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("title", "You need the user:write permission.");
    expect(button).toHaveAccessibleDescription("You need the user:write permission.");
  });

  it("shows the reason even when the caller also gives a title", () => {
    render(
      <Button title="Disables the user" disabledReason="Read-only role.">
        Disable user
      </Button>,
    );
    expect(screen.getByRole("button", { name: "Disable user" })).toHaveAttribute("title", "Read-only role.");
  });

  it("keeps the caller's title when it is enabled", () => {
    render(<Button title="Disables the user">Disable user</Button>);
    const button = screen.getByRole("button", { name: "Disable user" });
    expect(button).toBeEnabled();
    expect(button).toHaveAttribute("title", "Disables the user");
  });
});

describe("Table and Pagination", () => {
  it("renders rows under their headers", () => {
    render(
      <Table
        caption="Users"
        rows={[{ id: "1", name: "ada" }, { id: "2", name: "bob" }]}
        rowKey={(r) => r.id}
        columns={[{ key: "name", header: "Name", cell: (r) => r.name }]}
      />,
    );
    expect(screen.getByRole("table", { name: "Users" })).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Name" })).toBeInTheDocument();
    expect(screen.getAllByRole("row")).toHaveLength(3);
    expect(screen.getByRole("cell", { name: "bob" })).toBeInTheDocument();
  });

  it("enables only the directions that exist", async () => {
    const next = vi.fn();
    render(<Pagination hasPrevious={false} hasNext onPrevious={() => {}} onNext={next} />);
    expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();
    await userEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(next).toHaveBeenCalledOnce();
  });
});

describe("dialogs", () => {
  it("closes on Escape and gives focus back", async () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <>
        <button>opener</button>
        <Dialog open={false} title="Details" onClose={onClose}>
          body
        </Dialog>
      </>,
    );
    const opener = screen.getByRole("button", { name: "opener" });
    opener.focus();
    rerender(
      <>
        <button>opener</button>
        <Dialog open title="Details" onClose={onClose}>
          body
        </Dialog>
      </>,
    );
    expect(screen.getByRole("dialog", { name: "Details" })).toHaveFocus();
    await userEvent.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledOnce();
    rerender(
      <>
        <button>opener</button>
        <Dialog open={false} title="Details" onClose={onClose}>
          body
        </Dialog>
      </>,
    );
    expect(opener).toHaveFocus();
  });

  it("closes from its close button and from a click on the veil, not from a click inside", async () => {
    const onClose = vi.fn();
    render(
      <Dialog open title="Details" onClose={onClose}>
        <p>body text</p>
      </Dialog>,
    );
    await userEvent.click(screen.getByText("body text"));
    expect(onClose).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.mouseDown(screen.getByTestId("dialog-veil"));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("keeps focus on the field being typed in when the parent re-renders", async () => {
    function Host() {
      const [value, setValue] = useState("");
      // A new onClose function on every render, as callers usually write it.
      return (
        <Dialog open title="Edit" onClose={() => {}}>
          <label>
            Name
            <input value={value} onChange={(e) => setValue(e.target.value)} />
          </label>
        </Dialog>
      );
    }
    render(<Host />);
    const input = screen.getByLabelText("Name");
    await userEvent.type(input, "ada lovelace");
    expect(input).toHaveValue("ada lovelace");
    expect(input).toHaveFocus();
  });

  it("keeps Tab inside the dialog and stops the page behind from scrolling", async () => {
    const { rerender } = render(
      <>
        <button>outside</button>
        <Dialog open title="Two buttons" onClose={() => {}} footer={<button>last</button>}>
          <button>first</button>
        </Dialog>
      </>,
    );
    expect(document.body.style.overflow).toBe("hidden");
    const close = screen.getByRole("button", { name: "Close" });
    const last = screen.getByRole("button", { name: "last" });
    last.focus();
    await userEvent.tab();
    expect(close).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(last).toHaveFocus();
    expect(screen.getByRole("button", { name: "outside" })).not.toHaveFocus();
    rerender(
      <>
        <button>outside</button>
        <Dialog open={false} title="Two buttons" onClose={() => {}}>
          <button>first</button>
        </Dialog>
      </>,
    );
    expect(document.body.style.overflow).toBe("");
  });

  it("confirm: needs the name typed exactly before a dangerous action", async () => {
    const onConfirm = vi.fn();
    render(
      <ConfirmDialog open title="Disable user" body="This ends the user's sessions." confirmLabel="Disable" danger typeToConfirm="ada" typeLabel="Type the username" onConfirm={onConfirm} onCancel={() => {}} />,
    );
    const confirm = screen.getByRole("button", { name: "Disable" });
    expect(confirm).toBeDisabled();
    await userEvent.type(screen.getByLabelText("Type the username"), "ad");
    expect(confirm).toBeDisabled();
    await userEvent.type(screen.getByLabelText("Type the username"), "a");
    expect(confirm).toBeEnabled();
    await userEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledOnce();
  });
});

describe("SecretField", () => {
  it("shows the secret only when asked, and hides it again after 30 seconds", async () => {
    vi.useFakeTimers();
    try {
      const onReveal = vi.fn(async () => "s3cr3t-value");
      render(<SecretField onReveal={onReveal} canReveal />);
      expect(screen.getByLabelText("Hidden")).toBeInTheDocument();
      expect(screen.queryByText("s3cr3t-value")).not.toBeInTheDocument();
      expect(onReveal).not.toHaveBeenCalled();

      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Show secret" }));
      });
      expect(screen.getByText("s3cr3t-value")).toBeInTheDocument();

      act(() => vi.advanceTimersByTime(SECRET_VISIBLE_MS - 1));
      expect(screen.getByText("s3cr3t-value")).toBeInTheDocument();
      act(() => vi.advanceTimersByTime(1));
      expect(screen.queryByText("s3cr3t-value")).not.toBeInTheDocument();
      expect(screen.getByLabelText("Hidden")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("can be hidden by hand and copied", async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText }, language: "en" });
    render(<SecretField onReveal={async () => "abc"} canReveal />);
    await userEvent.click(screen.getByRole("button", { name: "Show secret" }));
    await userEvent.click(await screen.findByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith("abc");
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Hide" }));
    expect(screen.queryByText("abc")).not.toBeInTheDocument();
  });

  it("offers no way to ask when the admin may not see secrets", () => {
    const onReveal = vi.fn(async () => "abc");
    render(<SecretField onReveal={onReveal} canReveal={false} />);
    expect(screen.getByLabelText("Hidden")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("says why when the secret could not be fetched", async () => {
    render(<SecretField onReveal={async () => Promise.reject(new ApiError("REAUTH_REQUIRED", 403, "req-9"))} canReveal />);
    await userEvent.click(screen.getByRole("button", { name: "Show secret" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Please confirm it's you to continue.");
    expect(screen.getByLabelText("Hidden")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show secret" })).toBeEnabled();
  });

  it("a confirmation cannot be dismissed while its action is under way", async () => {
    const onCancel = vi.fn();
    const { rerender } = render(<ConfirmDialog open title="Delete it?" body="b" confirmLabel="Delete" busy onConfirm={() => {}} onCancel={onCancel} />);
    const dialog = screen.getByRole("dialog", { name: "Delete it?" });
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toBeDisabled();
    expect(within(dialog).getByRole("button", { name: "Delete" })).toBeDisabled();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    fireEvent.mouseDown(screen.getByTestId("dialog-veil"));
    expect(onCancel).not.toHaveBeenCalled();
    // Once the action is over it closes as usual.
    rerender(<ConfirmDialog open title="Delete it?" body="b" confirmLabel="Delete" onConfirm={() => {}} onCancel={onCancel} />);
    await userEvent.keyboard("{Escape}");
    expect(onCancel).toHaveBeenCalledTimes(1);
  });
});

describe("Table: what stays on one line (10-ui-ux 4.2.1)", () => {
  it("keeps every header and the columns marked nowrap on one line, and lets the others wrap", () => {
    render(
      <Table
        caption="Things"
        rowKey={(r) => r.id}
        rows={[{ id: "1", name: "A rather long name", state: "Active" }]}
        columns={[
          { key: "name", header: "Name", cell: (r) => r.name },
          { key: "state", header: "State", cell: (r) => r.state, nowrap: true },
        ]}
      />,
    );
    for (const header of screen.getAllByRole("columnheader")) expect(header).toHaveClass("whitespace-nowrap");
    // What does not fit scrolls sideways in a box the keyboard reaches.
    expect(screen.getByRole("region", { name: "Things" })).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("cell", { name: "Active" })).toHaveClass("whitespace-nowrap");
    expect(screen.getByRole("cell", { name: "A rather long name" })).not.toHaveClass("whitespace-nowrap");
  });
});

describe("Menu: what cannot be used, what is dangerous, where it is drawn", () => {
  const items = (picked: (what: string) => void, reasons: [string?, string?] = []): MenuItem[] => [
    { kind: "action", label: "Edit", onSelect: () => picked("edit"), disabledReason: reasons[0] },
    { kind: "separator" },
    { kind: "action", label: "Delete", danger: true, onSelect: () => picked("delete"), disabledReason: reasons[1] },
  ];

  it("keeps an unusable item in the menu, says why in view and to screen readers, and does nothing when it is picked", async () => {
    const picked = vi.fn();
    const user = userEvent.setup();
    render(<Menu label="More" trigger="More" items={items(picked, ["Not while it is in use."])} />);
    await user.click(screen.getByRole("button", { name: "More" }));
    const edit = screen.getByRole("menuitem", { name: "Edit" });
    expect(edit).toHaveAttribute("aria-disabled", "true");
    expect(edit).toHaveAccessibleDescription("Not while it is in use.");
    expect(within(edit).getByText("Not while it is in use.")).toBeVisible();
    await user.click(edit);
    expect(picked).not.toHaveBeenCalled();
    // Clicking inside the menu is not a click outside it: the menu stays.
    expect(screen.getByRole("menu")).toBeInTheDocument();
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect(picked).toHaveBeenCalledWith("delete");
  });

  it("says a reason shared by every unusable item once, at the top", async () => {
    const user = userEvent.setup();
    render(<Menu label="More" trigger="More" items={items(vi.fn(), ["Read only.", "Read only."])} />);
    await user.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getAllByText("Read only.")).toHaveLength(1);
    for (const item of screen.getAllByRole("menuitem")) expect(item).toHaveAccessibleDescription("Read only.");
  });

  it("shows a dangerous item in the danger color, after a line the arrow keys pass over", async () => {
    const user = userEvent.setup();
    render(<Menu label="More" trigger="More" items={items(vi.fn())} />);
    await user.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getByRole("separator")).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Delete" })).toHaveClass("text-(--color-danger)");
    expect(screen.getByRole("menuitem", { name: "Edit" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Delete" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Edit" })).toHaveFocus();
  });

  it("is drawn on the page, outside a box that scrolls, and closes on a click outside", async () => {
    const user = userEvent.setup();
    render(
      <div data-testid="box" className="overflow-x-auto">
        <Menu label="More" trigger="More" items={items(vi.fn())} />
      </div>,
    );
    await user.click(screen.getByRole("button", { name: "More" }));
    expect(within(screen.getByTestId("box")).queryByRole("menu")).not.toBeInTheDocument();
    expect(screen.getByRole("menu").parentElement).toBe(document.body);
    expect(screen.getByRole("menu")).toHaveClass("fixed");
    await user.click(document.body);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("stays inside a dialog around its button", async () => {
    const user = userEvent.setup();
    render(
      <Dialog open title="Box" onClose={() => undefined}>
        <Menu label="More" trigger="More" items={items(vi.fn())} />
      </Dialog>,
    );
    await user.click(screen.getByRole("button", { name: "More" }));
    expect(within(screen.getByRole("dialog", { name: "Box" })).getByRole("menu")).toBeInTheDocument();
  });

  it("stays on the screen when its button is near an edge", async () => {
    const user = userEvent.setup();
    vi.spyOn(document.documentElement, "clientWidth", "get").mockReturnValue(390);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(176);
    render(<Menu label="More" trigger="More" items={items(vi.fn())} />);
    const button = screen.getByRole("button", { name: "More" });
    // A button at the left of a phone's screen: a menu ending at its right edge would start off the screen.
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue({ left: 16, right: 96, top: 120, bottom: 164, width: 80, height: 44, x: 16, y: 120, toJSON: () => ({}) });
    await user.click(button);
    expect(screen.getByRole("menu").style.left).toBe("8px");
    await user.keyboard("{Escape}");
    // At the right, it ends at its button.
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue({ left: 300, right: 374, top: 120, bottom: 164, width: 74, height: 44, x: 300, y: 120, toJSON: () => ({}) });
    await user.click(button);
    expect(screen.getByRole("menu").style.left).toBe(`${374 - 176}px`);
    vi.restoreAllMocks();
  });

  it("can be as wide as its button", async () => {
    const user = userEvent.setup();
    render(<Menu label="Account" trigger="Account" matchWidth items={items(vi.fn())} />);
    const button = screen.getByRole("button", { name: "Account" });
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue({ left: 12, right: 234, top: 800, bottom: 850, width: 222, height: 50, x: 12, y: 800, toJSON: () => ({}) });
    await user.click(button);
    expect(screen.getByRole("menu").style.width).toBe("222px");
    expect(screen.getByRole("menu").style.left).toBe("12px");
  });
});
