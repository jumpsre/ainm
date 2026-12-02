import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";
import { useLangStore } from "../../i18n";
import { Button, ConfirmDialog, Dialog, EmptyState, ErrorState, ForbiddenState, Pagination, SECRET_VISIBLE_MS, SecretField, Skeleton, Table } from ".";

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
