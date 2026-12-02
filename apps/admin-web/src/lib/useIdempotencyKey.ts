import { useRef } from "react";
import { ApiError } from "../api/client";

/**
 * Sends requests of a form with an idempotency key. The key is reused only
 * to repeat a request whose outcome is not known: the same body again after
 * the server could not be reached or failed while answering. The server
 * then returns the first result instead of acting twice. Once the server
 * gave a definite answer, accepted or refused, the key is spent: sending
 * the same body again is a new request and gets a new key.
 */
export function useIdempotent() {
  const pending = useRef<{ body: string; key: string } | null>(null);
  return async <T>(body: unknown, request: (key: string) => Promise<T>): Promise<T> => {
    const text = JSON.stringify(body);
    if (pending.current?.body !== text) pending.current = { body: text, key: crypto.randomUUID() };
    try {
      const result = await request(pending.current.key);
      pending.current = null;
      return result;
    } catch (error) {
      const unknownOutcome = !(error instanceof ApiError) || error.code === "NETWORK" || error.status >= 500;
      if (!unknownOutcome) pending.current = null;
      throw error;
    }
  };
}
