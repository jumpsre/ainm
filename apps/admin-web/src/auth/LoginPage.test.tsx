import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import { api } from "../api/client";
import { Console } from "../App";
import { useToastStore } from "../components/ui";
import { useLangStore } from "../i18n";
import { renderWithApp } from "../test/render";
import { apiError, fakeServer, session } from "../test/server";
import { useAuthStore } from "./store";

function renderConsole() {
  return renderWithApp(<Console />);
}

/** The console is open: the signed-in admin's name is in the header. */
async function expectConsole() {
  expect(await screen.findByTestId("current-admin")).toHaveTextContent("Test Admin");
}

/** Signs out the way a person does: from the account menu at the foot of the navigation. */
async function signOut(user: ReturnType<typeof userEvent.setup>) {
  await user.click((await screen.findByTestId("current-admin")).closest("button")!);
  await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
}

const anonymous = { "GET /auth/me": () => apiError("UNAUTHENTICATED", 401) };

async function enterPassword(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByLabelText("Username"), "tester");
  await user.type(screen.getByLabelText("Password"), "correct horse");
  await user.click(screen.getByRole("button", { name: "Continue" }));
}

beforeEach(() => {
  useAuthStore.setState({ status: "loading", session: null });
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

describe("signing in", () => {
  it("shows the sign-in form when nobody is signed in", async () => {
    fakeServer(anonymous);
    renderConsole();
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  });

  it("says that it is for admins and that users sign in from the desktop client, on the first step only", async () => {
    fakeServer({ ...anonymous, "POST /auth/login": () => ({ body: { next: "totp" } }) });
    const user = userEvent.setup();
    renderConsole();
    const note = "This sign-in is for administrators. Users sign in from the desktop client.";
    expect(await screen.findByText(note)).toBeInTheDocument();
    await enterPassword(user);
    expect(await screen.findByLabelText("6-digit code")).toBeInTheDocument();
    expect(screen.queryByText(note)).not.toBeInTheDocument();
  });

  it("says the username or password is wrong, without saying which", async () => {
    fakeServer({ ...anonymous, "POST /auth/login": () => apiError("INVALID_CREDENTIALS", 401) });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);
    expect(await screen.findByRole("alert")).toHaveTextContent("The username or password is wrong.");
    expect(screen.getByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  });

  it("asks for an authenticator code and opens the console when it is right", async () => {
    const server = fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "totp" } }),
      "POST /auth/totp": () => ({ body: session(["dashboard:read"]) }),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);

    await user.type(await screen.findByLabelText("6-digit code"), "12a34b56");
    expect(screen.getByLabelText("6-digit code")).toHaveValue("123456");
    await user.click(screen.getByRole("button", { name: "Verify" }));

    await expectConsole();
    expect(server.calls.find((c) => c.key === "POST /auth/login")?.body).toEqual({ username: "tester", password: "correct horse" });
    expect(server.calls.find((c) => c.key === "POST /auth/totp")?.body).toEqual({ code: "123456" });
  });

  it("stays on the code step when the code is wrong", async () => {
    fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "totp" } }),
      "POST /auth/totp": () => apiError("TOTP_INVALID", 401),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);
    await user.type(await screen.findByLabelText("6-digit code"), "000000");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("That code is wrong or was already used.");
    expect(screen.getByRole("heading", { name: "Two-factor code" })).toBeInTheDocument();
  });

  it("makes an admin with an initial password set a new one first", async () => {
    const server = fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "password_change" } }),
      "POST /auth/password/initial": () => ({ body: { next: "totp" } }),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);

    expect(await screen.findByRole("heading", { name: "Set a new password" })).toBeInTheDocument();
    const submit = screen.getByRole("button", { name: "Continue" });
    await user.type(screen.getByLabelText("New password"), "short");
    expect(screen.getByText("Use at least 10 characters.")).toBeInTheDocument();
    expect(submit).toBeDisabled();

    await user.clear(screen.getByLabelText("New password"));
    await user.type(screen.getByLabelText("New password"), "a much longer one");
    await user.type(screen.getByLabelText("Repeat the new password"), "a much longer two");
    expect(screen.getByText("The two passwords are different.")).toBeInTheDocument();
    expect(submit).toBeDisabled();

    await user.clear(screen.getByLabelText("Repeat the new password"));
    await user.type(screen.getByLabelText("Repeat the new password"), "a much longer one");
    await user.click(submit);

    expect(await screen.findByRole("heading", { name: "Two-factor code" })).toBeInTheDocument();
    expect(server.calls.find((c) => c.key === "POST /auth/password/initial")?.body).toEqual({ new_password: "a much longer one" });
  });

  it("binds an authenticator the first time and shows the recovery codes once", async () => {
    const codes = ["aaaa-1111", "bbbb-2222", "cccc-3333", "dddd-4444", "eeee-5555", "ffff-6666", "gggg-7777", "hhhh-8888"];
    fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "totp_setup" } }),
      "POST /auth/totp/setup": () => ({ body: { secret: "JBSWY3DPEHPK3PXP", otpauth_url: "otpauth://totp/x" } }),
      "POST /auth/totp/confirm": () => ({ body: { recovery_codes: codes, session: session(["dashboard:read"]) } }),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);

    expect(await screen.findByTestId("totp-secret")).toHaveTextContent("JBSWY3DPEHPK3PXP");
    await user.type(screen.getByLabelText("6-digit code"), "654321");
    await user.click(screen.getByRole("button", { name: "Verify" }));

    expect(await screen.findByRole("heading", { name: "Save your recovery codes" })).toBeInTheDocument();
    for (const c of codes) expect(screen.getByText(c)).toBeInTheDocument();
    // Not in the console until the codes are acknowledged.
    expect(useAuthStore.getState().status).toBe("anonymous");

    await user.click(screen.getByRole("button", { name: "I have saved them" }));
    await expectConsole();
    expect(screen.queryByText(codes[0]!)).not.toBeInTheDocument();
  });

  it("signs in with a recovery code", async () => {
    const server = fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "totp" } }),
      "POST /auth/recovery": () => ({ body: session() }),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);
    await user.click(await screen.findByRole("button", { name: "Use a recovery code instead" }));
    await user.type(screen.getByLabelText("Recovery code"), "aaaa-1111");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    await expectConsole();
    expect(server.calls.find((c) => c.key === "POST /auth/recovery")?.body).toEqual({ code: "aaaa-1111" });
  });

  it("sends the CSRF token with requests that change something, and signs out", async () => {
    const server = fakeServer({
      "GET /auth/me": () => ({ body: session() }),
      "POST /auth/logout": () => ({ status: 204 }),
    });
    const user = userEvent.setup();
    renderConsole();
    await signOut(user);
    await waitFor(() => expect(screen.getByRole("heading", { name: "Sign in" })).toBeInTheDocument());
    const logout = server.calls.find((c) => c.key === "POST /auth/logout");
    expect(logout?.headers.get("X-CSRF-Token")).toBe("csrf-abc");
    expect(server.calls.find((c) => c.key === "GET /auth/me")?.headers.get("X-CSRF-Token")).toBeNull();
  });

  it("stays signed in and says so when signing out could not reach the server", async () => {
    fakeServer({
      "GET /auth/me": () => ({ body: session() }),
      "POST /auth/logout": () => apiError("SERVICE_UNAVAILABLE", 503),
    });
    const user = userEvent.setup();
    renderConsole();
    await signOut(user);
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not sign out. You are still signed in; try again.");
    expect(useAuthStore.getState().status).toBe("authenticated");
    expect(screen.getByTestId("current-admin")).toHaveTextContent("Test Admin");
  });

  it("returns to the sign-in page when any request finds the session ended", async () => {
    fakeServer({
      "GET /auth/me": () => ({ body: session() }),
      "GET /users": () => apiError("SESSION_REVOKED", 401),
    });
    renderConsole();
    await expectConsole();
    await expect(api.get("/users")).rejects.toMatchObject({ code: "SESSION_REVOKED" });
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(useAuthStore.getState().session).toBeNull();
  });

  it("says the service is unreachable instead of showing the sign-in form, and retries", async () => {
    let up = false;
    fakeServer({ "GET /auth/me": () => (up ? { body: session() } : apiError("SERVICE_UNAVAILABLE", 503)) });
    const user = userEvent.setup();
    renderConsole();
    expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
    expect(screen.queryByRole("heading", { name: "Sign in" })).not.toBeInTheDocument();
    up = true;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await expectConsole();
  });

  it("keeps the setup step, with a retry, when the setup key could not be fetched", async () => {
    let attempts = 0;
    const server = fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "totp_setup" } }),
      "POST /auth/totp/setup": () => (++attempts === 1 ? apiError("SERVICE_UNAVAILABLE", 503) : { body: { secret: "JBSWY3DPEHPK3PXP", otpauth_url: "otpauth://totp/x" } }),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);
    expect(await screen.findByRole("heading", { name: "Set up two-factor sign-in" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
    expect(screen.getByRole("button", { name: "Verify" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Get a setup key" }));
    expect(await screen.findByTestId("totp-secret")).toHaveTextContent("JBSWY3DPEHPK3PXP");
    expect(screen.getByRole("link", { name: "Open in an authenticator app on this device" })).toHaveAttribute("href", "otpauth://totp/x");
    // The password was asked for once.
    expect(server.keys().filter((k) => k === "POST /auth/login")).toHaveLength(1);
  });

  it("goes back to the password step when the time for the remaining steps ran out", async () => {
    fakeServer({
      ...anonymous,
      "POST /auth/login": () => ({ body: { next: "totp" } }),
      "POST /auth/totp": () => apiError("UNAUTHENTICATED", 401),
    });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);
    await user.type(await screen.findByLabelText("6-digit code"), "123456");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("That took too long. Sign in again from the start.");
    expect(screen.getByLabelText("Password")).toHaveValue("");
  });

  it("offers a way back to the password step from the later steps", async () => {
    fakeServer({ ...anonymous, "POST /auth/login": () => ({ body: { next: "totp" } }) });
    const user = userEvent.setup();
    renderConsole();
    await enterPassword(user);
    await screen.findByRole("heading", { name: "Two-factor code" });
    await user.click(screen.getByRole("button", { name: "Start over" }));
    expect(screen.getByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("treats signing out of a session that already ended as signed out", async () => {
    fakeServer({
      "GET /auth/me": () => ({ body: session() }),
      "POST /auth/logout": () => apiError("UNAUTHENTICATED", 401),
    });
    const user = userEvent.setup();
    renderConsole();
    await signOut(user);
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByText("Could not sign out. You are still signed in; try again.")).not.toBeInTheDocument();
  });
});
