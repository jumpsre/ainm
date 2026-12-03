import { defineConfig } from "@playwright/test";

// The same flow runs three times: in the light theme, in the dark theme and
// at the width of a phone. One at a time: they share one server and database.
export default defineConfig({
  testDir: "web",
  outputDir: process.env.E2E_OUTPUT,
  workers: 1,
  retries: 0,
  forbidOnly: true,
  timeout: 420_000,
  expect: { timeout: 15_000 },
  reporter: [["list"]],
  use: { baseURL: process.env.E2E_WEB, locale: "en-US", browserName: "chromium", trace: "retain-on-failure", screenshot: "only-on-failure" },
  projects: [
    { name: "light", use: { colorScheme: "light", viewport: { width: 1440, height: 900 } } },
    { name: "dark", use: { colorScheme: "dark", viewport: { width: 1440, height: 900 } } },
    { name: "phone", use: { colorScheme: "light", viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true } },
  ],
});
