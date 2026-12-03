import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useFormState } from "./useFormState";

type Source = { name: string };
const toFields = (source?: Source) => ({ name: source?.name ?? "", token: "" });

describe("a dialog's form", () => {
  it("is filled when the dialog opens and emptied when it closes, so nothing typed stays in memory", () => {
    const source = { name: "tokyo-panel" };
    const { result, rerender } = renderHook(({ open }) => useFormState(open, source, toFields), { initialProps: { open: false } });
    rerender({ open: true });
    expect(result.current.form).toEqual({ name: "tokyo-panel", token: "" });
    act(() => result.current.set("token", "tok-SECRET"));
    expect(result.current.form.token).toBe("tok-SECRET");
    rerender({ open: false });
    expect(result.current.form).toEqual({ name: "", token: "" });
    expect(result.current.base).toBeUndefined();
    expect(JSON.stringify(result.current)).not.toContain("tok-SECRET");
    // Opening again starts from the source, not from what was typed before.
    rerender({ open: true });
    expect(result.current.form).toEqual({ name: "tokyo-panel", token: "" });
  });
});
