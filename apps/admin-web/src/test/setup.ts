import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

afterEach(() => {
  // Some test files run in Node, without a document.
  if (typeof document === "undefined") return;
  cleanup();
  localStorage.clear();
  document.documentElement.removeAttribute("data-theme");
});
