import type { components } from "./schema";

export type Schemas = components["schemas"];
export type ErrorCode = Schemas["ErrorCode"] | "NETWORK";

const BASE = "/admin/v1";

/** A failed request, with the contract's error code. */
export class ApiError extends Error {
  readonly code: ErrorCode;
  readonly status: number;
  readonly requestId: string;
  readonly details: Record<string, unknown>;

  constructor(code: ErrorCode, status: number, requestId = "", details: Record<string, unknown> = {}) {
    super(code);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
    this.requestId = requestId;
    this.details = details;
  }
}

let csrfToken = "";

/** The token the session gave us; sent with every request that changes something. */
export function setCsrfToken(token: string) {
  csrfToken = token;
}

let onSessionLost: (() => void) | null = null;

/**
 * Registers what to do when the server says the session is no longer
 * valid: it timed out, was revoked, or the admin was disabled.
 */
export function setSessionLostHandler(handler: (() => void) | null) {
  onSessionLost = handler;
}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

type Options = {
  query?: Record<string, string | number | boolean | undefined | null>;
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
};

function url(path: string, query?: Options["query"]): string {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(query ?? {})) {
    if (v !== undefined && v !== null && v !== "") params.set(k, String(v));
  }
  const qs = params.toString();
  return BASE + path + (qs ? `?${qs}` : "");
}

function isErrorBody(v: unknown): v is Schemas["ErrorResponse"] {
  return typeof v === "object" && v !== null && typeof (v as { error?: { code?: unknown } }).error?.code === "string";
}

/** Calls the admin API. Resolves with the parsed body, or undefined for 204. */
export async function request<T>(method: Method, path: string, options: Options = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json", ...options.headers };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET" && csrfToken) headers["X-CSRF-Token"] = csrfToken;

  let response: Response;
  try {
    response = await fetch(url(path, options.query), {
      method,
      headers,
      credentials: "same-origin",
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
    });
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === "AbortError") throw cause;
    throw new ApiError("NETWORK", 0);
  }

  if (response.status === 204) return undefined as T;

  const text = await response.text();
  let parsed: unknown;
  try {
    parsed = text ? JSON.parse(text) : undefined;
  } catch {
    parsed = undefined;
  }

  if (!response.ok) {
    if (isErrorBody(parsed)) {
      const e = parsed.error;
      if (e.code === "UNAUTHENTICATED" || e.code === "SESSION_REVOKED") onSessionLost?.();
      throw new ApiError(e.code, response.status, e.request_id, e.details ?? {});
    }
    throw new ApiError(response.status === 503 ? "SERVICE_UNAVAILABLE" : "INTERNAL", response.status);
  }
  // CSV and other text responses are returned as they are.
  return (parsed === undefined ? text : parsed) as T;
}

export const api = {
  get: <T>(path: string, options?: Options) => request<T>("GET", path, options),
  post: <T>(path: string, body?: unknown, options?: Options) => request<T>("POST", path, { ...options, body }),
  put: <T>(path: string, body?: unknown, options?: Options) => request<T>("PUT", path, { ...options, body }),
  patch: <T>(path: string, body?: unknown, options?: Options) => request<T>("PATCH", path, { ...options, body }),
  delete: <T>(path: string, options?: Options) => request<T>("DELETE", path, options),
};
