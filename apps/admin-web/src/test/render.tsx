import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { setCsrfToken } from "../api/client";
import { useAuthStore, type Session } from "../auth/store";
import { Toaster } from "../components/ui";

/** Renders something that needs the router, the query client and the toaster. */
export function renderWithApp(ui: ReactNode, route = "/") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[route]}>
        {ui}
        <Toaster />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

/** Renders one page at a route, as a signed-in admin with the given permissions. */
export function renderPage(element: ReactNode, options: { path?: string; route?: string; session: unknown }) {
  const session = options.session as Session;
  setCsrfToken(session.csrf_token);
  useAuthStore.setState({ status: "authenticated", session, loadError: null });
  return renderWithApp(
    <Routes>
      <Route path={options.path ?? "/"} element={element} />
      <Route path="*" element={<p>other page</p>} />
    </Routes>,
    options.route ?? options.path ?? "/",
  );
}
