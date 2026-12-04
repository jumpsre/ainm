import { within } from "@testing-library/react";
import { expect } from "vitest";

/**
 * The text is in the row twice: in its own column, and in the name cell for
 * narrow screens, where that column is left out. CSS hides one of the two;
 * the tests see both, so they check that exactly one is the narrow copy.
 */
export function shownInColumnAndNarrow(row: HTMLElement, text: string | RegExp) {
  const found = within(row).getAllByText(text);
  expect(found, String(text)).toHaveLength(2);
  expect(found.filter((e) => e.closest("[data-narrow]")), `narrow copy of ${String(text)}`).toHaveLength(1);
}
