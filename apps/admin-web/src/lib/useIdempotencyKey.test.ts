import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { useIdempotent } from "./useIdempotencyKey";

describe("idempotency keys", () => {
  const setup = () => {
    const keys: string[] = [];
    const { result } = renderHook(() => useIdempotent());
    const send = (body: unknown, outcome?: unknown) =>
      result.current(body, async (key) => {
        keys.push(key);
        if (outcome) throw outcome;
        return "ok";
      }).catch(() => "failed");
    return { keys, send };
  };

  it("repeats with the same key only while the outcome of the request is not known", async () => {
    const { keys, send } = setup();
    await send({ a: 1 }, new ApiError("NETWORK", 0));
    await send({ a: 1 }, new ApiError("INTERNAL", 500));
    await send({ a: 1 }, new TypeError("broken"));
    await send({ a: 1 });
    expect(new Set(keys).size).toBe(1);
  });

  it("uses a new key once the server answered, whether it accepted or refused", async () => {
    const { keys, send } = setup();
    await send({ a: 1 });
    await send({ a: 1 }, new ApiError("IP_NOT_AVAILABLE", 409));
    await send({ a: 1 }, new ApiError("VALIDATION_FAILED", 400));
    await send({ a: 1 });
    expect(new Set(keys).size).toBe(4);
  });

  it("uses a new key when what is sent changed, even while the first outcome is unknown", async () => {
    const { keys, send } = setup();
    await send({ a: 1 }, new ApiError("NETWORK", 0));
    await send({ a: 2 }, new ApiError("NETWORK", 0));
    expect(keys[0]).not.toBe(keys[1]);
  });
});
