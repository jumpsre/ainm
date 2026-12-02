import { create } from "zustand";
import { cn } from "./cn";

type Toast = { id: number; text: string; tone: "info" | "error" };

type ToastState = {
  toasts: Toast[];
  show: (text: string, tone?: Toast["tone"]) => void;
  dismiss: (id: number) => void;
};

let nextId = 1;
const LIFETIME_MS = 5000;

export const useToastStore = create<ToastState>((set, get) => ({
  toasts: [],
  show: (text, tone = "info") => {
    const id = nextId++;
    set({ toasts: [...get().toasts, { id, text, tone }] });
    setTimeout(() => get().dismiss(id), LIFETIME_MS);
  },
  dismiss: (id) => set({ toasts: get().toasts.filter((t) => t.id !== id) }),
}));

/** Shows brief messages about things that just happened. */
export function Toaster() {
  const toasts = useToastStore((s) => s.toasts);
  return (
    <div aria-live="polite" className="pointer-events-none fixed right-4 bottom-4 z-50 flex flex-col gap-2">
      {toasts.map((toast) => (
        <div
          key={toast.id}
          role={toast.tone === "error" ? "alert" : "status"}
          className={cn(
            "pointer-events-auto rounded-lg border bg-(--color-surface) px-4 py-3 text-sm shadow-md",
            toast.tone === "error" ? "border-(--color-danger) text-(--color-danger)" : "border-(--color-border)",
          )}
        >
          {toast.text}
        </div>
      ))}
    </div>
  );
}
