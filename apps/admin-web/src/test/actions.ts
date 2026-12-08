import { screen, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { expect } from "vitest";

/**
 * A row action, by its accessible name (docs/design/10-ui-ux.md 4.2.1): a
 * button in the row, or an item of a row's "More" menu, which this opens.
 * The phone's "Actions" menu holds the same actions and is left alone.
 */
export async function rowAction(user: UserEvent, name: string | RegExp): Promise<HTMLElement> {
  const shown = screen.queryByRole("button", { name });
  if (shown) return shown;
  // A menu left open by an earlier look closes first: a second click on its button would close it.
  const open = screen.queryByRole("menu");
  if (open) {
    const item = within(open).queryByRole("menuitem", { name });
    if (item) return item;
    await user.keyboard("{Escape}");
  }
  for (const more of screen.queryAllByRole("button", { name: /^More actions: / })) {
    await user.click(more);
    const item = screen.queryByRole("menuitem", { name });
    if (item) return item;
    await user.keyboard("{Escape}");
  }
  throw new Error(`no row action named ${String(name)}`);
}

/** The action is there but cannot be used, and says why. */
export function expectUnusable(action: HTMLElement, reason: string, what = "") {
  if (action.getAttribute("role") === "menuitem") expect(action, what).toHaveAttribute("aria-disabled", "true");
  else expect(action, what).toBeDisabled();
  expect(action, what).toHaveAccessibleDescription(reason);
}
