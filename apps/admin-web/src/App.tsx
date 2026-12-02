import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { ApiError } from "./api/client";
import { LoginPage } from "./auth/LoginPage";
import { hasPermission, useAuthStore } from "./auth/store";
import { EmptyState, ErrorState, ForbiddenState, Skeleton, Toaster } from "./components/ui";
import { useLang, useT } from "./i18n";
import { AppLayout } from "./layout/AppLayout";
import { pages as allPages, type PageEntry } from "./pages/registry";
import { applyTheme, useThemeStore } from "./theme/theme";

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        // A request the server refused will be refused again; only network trouble is retried.
        retry: (count, error) => error instanceof ApiError && error.code === "NETWORK" && count < 2,
        refetchOnWindowFocus: false,
      },
    },
  });
}

/** Opens a page if the admin may see it, and says so if not. */
function Guarded({ page }: { page: PageEntry }) {
  const session = useAuthStore((s) => s.session);
  if (page.permission && !hasPermission(session, page.permission)) return <ForbiddenState />;
  return <>{page.element}</>;
}

function NotFound() {
  const t = useT();
  return <EmptyState title={t("state.notFound.title")} />;
}

/** The console: the sign-in flow when nobody is signed in, the pages otherwise. */
export function Console({ pages = allPages }: { pages?: PageEntry[] }) {
  const status = useAuthStore((s) => s.status);
  const load = useAuthStore((s) => s.load);
  const loadError = useAuthStore((s) => s.loadError);
  const themeChoice = useThemeStore((s) => s.choice);
  const lang = useLang();

  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => applyTheme(themeChoice), [themeChoice]);
  useEffect(() => {
    document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
  }, [lang]);

  if (status === "loading") return <Skeleton rows={6} />;
  if (status === "unavailable") return <ErrorState error={loadError} onRetry={() => void load()} />;
  if (status === "anonymous") return <LoginPage />;
  return (
    <AppLayout pages={pages}>
      <Routes>
        {pages.map((page) => (
          <Route key={page.path} path={page.path} element={<Guarded page={page} />} />
        ))}
        <Route path="*" element={<NotFound />} />
      </Routes>
    </AppLayout>
  );
}

export default function App() {
  const [queryClient] = useState(makeQueryClient);
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Console />
        <Toaster />
      </BrowserRouter>
    </QueryClientProvider>
  );
}
