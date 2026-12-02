import type { MessageKey, Translate } from "../i18n";
import { ApiError, type ErrorCode } from "./client";

/** The message key of an error code. Every code of the contract has one. */
export function errorKey(code: ErrorCode): MessageKey {
  return `error.${code}` as MessageKey;
}

/** What to tell the person about a failure. */
export function errorMessage(t: Translate, error: unknown): string {
  if (error instanceof ApiError) return t(errorKey(error.code));
  return t("error.INTERNAL");
}

export function requestIdOf(error: unknown): string {
  return error instanceof ApiError ? error.requestId : "";
}
