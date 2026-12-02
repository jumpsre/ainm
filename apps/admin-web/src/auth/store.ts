import { create } from "zustand";
import { api, ApiError, setCsrfToken, setSessionLostHandler, type Schemas } from "../api/client";

export type Session = Schemas["SessionInfo"];

type AuthState = {
  /** "unavailable": the server could not be asked, so nobody knows who is signed in. */
  status: "loading" | "anonymous" | "authenticated" | "unavailable";
  session: Session | null;
  /** Why the server could not be asked, when status is "unavailable". */
  loadError: unknown;
  /** Asks the server who is signed in. */
  load: () => Promise<void>;
  setSession: (session: Session) => void;
  /** Ends the session on the server. Rejects, and keeps the session, when the server could not be told. */
  signOut: () => Promise<void>;
  /** Forgets the session locally, after the server said it is gone. */
  clear: () => void;
};

export const useAuthStore = create<AuthState>((set, get) => ({
  status: "loading",
  session: null,
  loadError: null,
  load: async () => {
    try {
      get().setSession(await api.get<Session>("/auth/me"));
    } catch (error) {
      // Only "not signed in" leads to the sign-in page. A server that cannot
      // be reached is said to be unreachable, not mistaken for signed out.
      if (error instanceof ApiError && error.status === 401) get().clear();
      else set({ status: "unavailable", session: null, loadError: error });
    }
  },
  setSession: (session) => {
    setCsrfToken(session.csrf_token);
    set({ status: "authenticated", session, loadError: null });
  },
  signOut: async () => {
    try {
      await api.post<void>("/auth/logout");
    } catch (error) {
      // A session that was already gone is signed out: that is not a failure.
      if (!(error instanceof ApiError && error.status === 401)) throw error;
    }
    get().clear();
  },
  clear: () => {
    setCsrfToken("");
    set({ status: "anonymous", session: null, loadError: null });
  },
}));

// A session that ended on the server ends here too, whichever request found out.
setSessionLostHandler(() => {
  if (useAuthStore.getState().status === "authenticated") useAuthStore.getState().clear();
});

/** Whether the signed-in admin holds a permission of the contract, such as "user:write". */
export function hasPermission(session: Session | null, permission: string): boolean {
  return session !== null && session.permissions.includes(permission);
}

export function useCan(permission: string): boolean {
  return useAuthStore((s) => hasPermission(s.session, permission));
}
