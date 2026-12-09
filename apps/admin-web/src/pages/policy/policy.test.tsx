import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import { useToastStore } from "../../components/ui";
import { useLangStore } from "../../i18n";
import { renderPage } from "../../test/render";
import { apiError, fakeServer, session } from "../../test/server";
import { LIMITS, formOf, hasProblems, inputOf, problemsOf, type Policy } from "./model";
import { PolicyPage } from "./PolicyPage";

const editor = session(["policy:read", "policy:write"], ["network_admin"]);
const viewer = session(["policy:read"], ["auditor"]);
const READ_ONLY = "Your role can view this but not change it.";

function policy(over: Partial<Policy> = {}): Policy {
  return {
    version: 3,
    mode: "rule",
    ipv6: false,
    dns: { enhanced_mode: "fake-ip", nameservers: ["1.1.1.1", "dns.example.test"] },
    rules: [
      { type: "DOMAIN-SUFFIX", value: "example.test", target: "PROXY" },
      { type: "GEOIP", value: "CN", target: "DIRECT" },
      { type: "DOMAIN-KEYWORD", value: "ads", target: "REJECT" },
    ],
    reconnect: { max_attempts: 5, backoff_seconds: [1, 2, 5] },
    diagnostics: { critical: ["egress", "dns"], ttl_seconds: 300 },
    sync: { poll_seconds: 60, offline_lease_hours: 24 },
    updated_at: "2026-12-01T08:00:00Z",
    updated_by: "root-admin",
    ...over,
  };
}
/** The policy without who stored it and when: what an admin sends. */
const input = (p: Policy) => Object.fromEntries(Object.entries(p).filter(([key]) => key !== "updated_at" && key !== "updated_by")) as Omit<Policy, "updated_at" | "updated_by">;

beforeEach(() => {
  useLangStore.setState({ choice: "en" });
  useToastStore.setState({ toasts: [] });
});

describe("the policy as a form", () => {
  it("round-trips: a policy read into the form is stored as it was", () => {
    const p = policy();
    expect(inputOf(formOf(p), p.version)).toEqual(input(p));
    expect(hasProblems(problemsOf(formOf(p)))).toBe(false);
  });

  it("holds to the limits of the contract", () => {
    const form = formOf(policy());
    const keys = (change: Partial<typeof form>) => {
      const { ruleValues, ...rest } = problemsOf({ ...form, ...change });
      return [...Object.keys(rest), ...(ruleValues.length ? [`rules:${ruleValues.join(",")}`] : [])].sort();
    };
    expect(keys({})).toEqual([]);
    // DNS servers: one to eight, each a single word.
    expect(keys({ nameservers: "" })).toEqual(["nameservers"]);
    expect(keys({ nameservers: Array.from({ length: 9 }, (_, i) => `10.0.0.${i}`).join("\n") })).toEqual(["nameservers"]);
    expect(keys({ nameservers: Array.from({ length: 8 }, (_, i) => `10.0.0.${i}`).join("\n") })).toEqual([]);
    expect(keys({ nameservers: "1.1.1.1 8.8.8.8" })).toEqual(["nameservers"]);
    expect(keys({ nameservers: "x".repeat(254) })).toEqual(["nameservers"]);
    // Rules: at most 2000, each with a value.
    const rule = { type: "DOMAIN" as const, value: "a.test", target: "PROXY" as const };
    expect(keys({ rules: Array.from({ length: LIMITS.rules }, () => rule) })).toEqual([]);
    expect(keys({ rules: Array.from({ length: LIMITS.rules + 1 }, () => rule) })).toEqual(["rules"]);
    expect(keys({ rules: [rule, { ...rule, value: "  " }, { ...rule, value: "x".repeat(254) }] })).toEqual(["rules:1,2"]);
    // Numbers: whole, and inside the range.
    for (const [field, low, high] of [["maxAttempts", 0, 100], ["ttlSeconds", 60, 86400], ["pollSeconds", 30, 3600], ["leaseHours", 1, 168]] as const) {
      expect(keys({ [field]: String(low) }), field).toEqual([]);
      expect(keys({ [field]: String(high) }), field).toEqual([]);
      expect(keys({ [field]: String(high + 1) }), field).toEqual([field]);
      if (low > 0) expect(keys({ [field]: String(low - 1) }), field).toEqual([field]);
      for (const odd of ["", "1.5", "-1", "1e2", "ten"]) expect(keys({ [field]: odd }), `${field} ${odd}`).toEqual([field]);
    }
    // Waits: one to ten of them, each from 1 to 600.
    expect(keys({ backoff: "1" })).toEqual([]);
    expect(keys({ backoff: Array.from({ length: 10 }, () => "600").join(",") })).toEqual([]);
    for (const bad of ["", Array.from({ length: 11 }, () => "1").join(","), "0, 5", "5, 601", "1, two"]) expect(keys({ backoff: bad }), bad).toEqual(["backoff"]);
  });

  it("stores what the admin typed, trimmed, in the order of the contract", () => {
    const form = { ...formOf(policy()), nameservers: " 9.9.9.9 \n\n dns.example.test ", backoff: " 3 ,4,, 5 ", critical: ["webrtc", "egress"] as Policy["diagnostics"]["critical"], rules: [{ type: "DOMAIN" as const, value: "  a.test ", target: "DIRECT" as const }] };
    const stored = inputOf(form, 9);
    expect(stored.version).toBe(9);
    expect(stored.dns.nameservers).toEqual(["9.9.9.9", "dns.example.test"]);
    expect(stored.reconnect.backoff_seconds).toEqual([3, 4, 5]);
    expect(stored.diagnostics.critical).toEqual(["egress", "webrtc"]);
    expect(stored.rules).toEqual([{ type: "DOMAIN", value: "a.test", target: "DIRECT" }]);
  });
});

describe("network policy page", () => {
  it("shows a skeleton, then the failure with a retry, and the no-access page for a 403", async () => {
    let failing = true;
    fakeServer({ "GET /policies/default": () => (failing ? apiError("SERVICE_UNAVAILABLE", 503) : { body: policy() }) });
    const view = renderPage(<PolicyPage />, { session: editor });
    expect(screen.getByRole("status", { name: "Loading…" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable.");
    failing = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByLabelText("Proxy mode")).toHaveValue("rule");
    view.unmount();
    fakeServer({ "GET /policies/default": () => apiError("PERMISSION_DENIED", 403) });
    renderPage(<PolicyPage />, { session: editor });
    expect(await screen.findByRole("heading", { name: "You don't have access to this page" })).toBeInTheDocument();
  });

  it("shows every part of the policy, and who changed it last", async () => {
    fakeServer({ "GET /policies/default": () => ({ body: policy() }) });
    renderPage(<PolicyPage />, { session: editor });
    expect(await screen.findByText(/^Version 3, last changed by root-admin on /)).toBeInTheDocument();
    // Nothing changed yet: Save is greyed out and says why (10-ui-ux 4.2.3).
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save" })).toHaveAccessibleDescription("No changes yet");
    expect(screen.getByLabelText("Proxy mode")).toHaveValue("rule");
    expect(screen.getByRole("switch", { name: "Allow IPv6" })).not.toBeChecked();
    expect(screen.getByLabelText("Enhanced mode")).toHaveValue("fake-ip");
    expect(screen.getByLabelText("Upstream DNS servers")).toHaveValue("1.1.1.1\ndns.example.test");
    const rules = screen.getAllByRole("group", { name: /^Rule \d+$/ });
    expect(rules).toHaveLength(3);
    expect(within(rules[1]!).getByLabelText("Matches")).toHaveValue("GEOIP");
    expect(within(rules[1]!).getByLabelText("Value")).toHaveValue("CN");
    expect(within(rules[1]!).getByLabelText("Send to")).toHaveValue("DIRECT");
    expect(screen.getByLabelText("Attempts")).toHaveValue("5");
    expect(screen.getByLabelText("Waits between attempts")).toHaveValue("1, 2, 5");
    expect(screen.getByRole("switch", { name: "Exit IP" })).toBeChecked();
    expect(screen.getByRole("switch", { name: "DNS leak" })).toBeChecked();
    expect(screen.getByRole("switch", { name: "WebRTC leak" })).not.toBeChecked();
    expect(screen.getByLabelText("A result stays valid for")).toHaveValue("300");
    expect(screen.getByLabelText("Ask the server every")).toHaveValue("60");
    expect(screen.getByLabelText("Offline lease")).toHaveValue("24");
    // Nothing was changed yet, so there is nothing to save.
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    // No field takes free text that could be a command, a path or an address to fetch.
    expect(screen.queryByLabelText(/command|script|path|url/i)).not.toBeInTheDocument();
  });

  it("stores the whole policy as the contract wants it, only after the confirmation", async () => {
    const before = policy();
    let current = before;
    const server = fakeServer({
      "GET /policies/default": () => ({ body: current }),
      "PUT /policies/default": (body) => {
        current = { ...(body as ReturnType<typeof input>), version: before.version + 1, updated_at: "2026-12-03T01:00:00Z", updated_by: "tester" };
        return { body: current };
      },
    });
    const ue = userEvent.setup();
    renderPage(<PolicyPage />, { session: editor });
    await ue.selectOptions(await screen.findByLabelText("Proxy mode"), "global");
    expect(screen.getByText("All traffic goes through the proxy. The rules are kept but not used.")).toBeInTheDocument();
    await ue.click(screen.getByRole("switch", { name: "Allow IPv6" }));
    await ue.selectOptions(screen.getByLabelText("Enhanced mode"), "redir-host");
    await ue.clear(screen.getByLabelText("Upstream DNS servers"));
    await ue.type(screen.getByLabelText("Upstream DNS servers"), "9.9.9.9");
    await ue.clear(screen.getByLabelText("Attempts"));
    await ue.type(screen.getByLabelText("Attempts"), "0");
    await ue.clear(screen.getByLabelText("Waits between attempts"));
    await ue.type(screen.getByLabelText("Waits between attempts"), "3, 30");
    await ue.click(screen.getByRole("switch", { name: "WebRTC leak" }));
    await ue.click(screen.getByRole("switch", { name: "DNS leak" }));
    await ue.clear(screen.getByLabelText("A result stays valid for"));
    await ue.type(screen.getByLabelText("A result stays valid for"), "600");
    await ue.clear(screen.getByLabelText("Ask the server every"));
    await ue.type(screen.getByLabelText("Ask the server every"), "120");
    await ue.clear(screen.getByLabelText("Offline lease"));
    await ue.type(screen.getByLabelText("Offline lease"), "48");

    await ue.click(screen.getByRole("button", { name: "Save" }));
    const dialog = screen.getByRole("dialog", { name: "Replace the default policy?" });
    expect(dialog).toHaveTextContent("Every user gets a new configuration version");
    expect(server.keys()).not.toContain("PUT /policies/default");
    await ue.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(server.keys()).not.toContain("PUT /policies/default");

    await ue.click(screen.getByRole("button", { name: "Save" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Replace the policy" }));
    expect(await screen.findByText("The policy was replaced.")).toBeInTheDocument();
    const puts = server.calls.filter((c) => c.key === "PUT /policies/default");
    expect(puts).toHaveLength(1);
    expect(puts[0]!.body).toEqual({
      version: 3,
      mode: "global",
      ipv6: true,
      dns: { enhanced_mode: "redir-host", nameservers: ["9.9.9.9"] },
      rules: before.rules,
      reconnect: { max_attempts: 0, backoff_seconds: [3, 30] },
      diagnostics: { critical: ["egress", "webrtc"], ttl_seconds: 600 },
      sync: { poll_seconds: 120, offline_lease_hours: 48 },
    });
    expect(puts[0]!.headers.get("X-CSRF-Token")).toBe("csrf-abc");
    // The form now starts from what was stored: the new version, and nothing to save.
    expect(await screen.findByText(/^Version 4, last changed by tester on /)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("adds, removes and reorders rules, and stores them in the order shown", async () => {
    const server = fakeServer({ "GET /policies/default": () => ({ body: policy() }), "PUT /policies/default": (body) => ({ body: { ...policy(), ...(body as object), version: 4 } }) });
    const ue = userEvent.setup();
    renderPage(<PolicyPage />, { session: editor });
    await screen.findByLabelText("Proxy mode");
    const rule = (n: number) => screen.getByRole("group", { name: `Rule ${n}` });
    // The ends cannot move further.
    expect(screen.getByRole("button", { name: "Move up: rule 1" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Move down: rule 3" })).toBeDisabled();

    await ue.click(screen.getByRole("button", { name: "Move down: rule 1" }));
    expect(within(rule(1)).getByLabelText("Value")).toHaveValue("CN");
    expect(within(rule(2)).getByLabelText("Value")).toHaveValue("example.test");
    await ue.click(screen.getByRole("button", { name: "Remove: rule 3" }));
    expect(screen.getAllByRole("group", { name: /^Rule \d+$/ })).toHaveLength(2);

    await ue.click(screen.getByRole("button", { name: "Add rule" }));
    // A new rule has no value yet: it says so, and the policy cannot be saved.
    expect(within(rule(3)).getByText("Enter what the rule matches.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await ue.selectOptions(within(rule(3)).getByLabelText("Matches"), "IP-CIDR");
    await ue.type(within(rule(3)).getByLabelText("Value"), "203.0.113.0/24");
    await ue.selectOptions(within(rule(3)).getByLabelText("Send to"), "REJECT");
    await ue.click(screen.getByRole("button", { name: "Move up: rule 3" }));
    await ue.click(screen.getByRole("button", { name: "Move up: rule 2" }));

    await ue.click(screen.getByRole("button", { name: "Save" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Replace the policy" }));
    await screen.findByText("The policy was replaced.");
    expect((server.calls.find((c) => c.key === "PUT /policies/default")!.body as Policy).rules).toEqual([
      { type: "IP-CIDR", value: "203.0.113.0/24", target: "REJECT" },
      { type: "GEOIP", value: "CN", target: "DIRECT" },
      { type: "DOMAIN-SUFFIX", value: "example.test", target: "PROXY" },
    ]);
  });

  it("says next to the field what is wrong, and does not save until it is right", async () => {
    const server = fakeServer({ "GET /policies/default": () => ({ body: policy() }) });
    const ue = userEvent.setup();
    renderPage(<PolicyPage />, { session: editor });
    const save = () => screen.getByRole("button", { name: "Save" });
    const retype = async (label: string, value: string) => {
      await ue.clear(screen.getByLabelText(label));
      if (value) await ue.type(screen.getByLabelText(label), value);
    };
    await screen.findByLabelText("Proxy mode");
    const cases: Array<[string, string, string, string]> = [
      ["Upstream DNS servers", "", "Enter the servers one per line: from 1 to 8.", "1.1.1.1"],
      ["Attempts", "101", "Enter a whole number from 0 to 100.", "7"],
      ["Waits between attempts", "0, 5", "Enter 1 to 10 whole numbers from 1 to 600, separated by commas.", "2, 4"],
      ["A result stays valid for", "59", "Enter a whole number from 60 to 86400.", "120"],
      ["Ask the server every", "3601", "Enter a whole number from 30 to 3600.", "45"],
      ["Offline lease", "169", "Enter a whole number from 1 to 168.", "12"],
    ];
    for (const [label, bad, message, good] of cases) {
      await retype(label, bad);
      expect(screen.getByText(message), label).toBeInTheDocument();
      // The description is the problem, followed by the field's unit where it has one.
      expect(screen.getByLabelText(label), label).toHaveAccessibleDescription(expect.stringContaining(message));
      expect(save(), label).toBeDisabled();
      await retype(label, good);
      expect(screen.queryByText(message), label).not.toBeInTheDocument();
      expect(save(), label).toBeEnabled();
    }
    // Submitting with Enter while something is wrong sends nothing either.
    await retype("Attempts", "abc");
    await ue.type(screen.getByLabelText("Attempts"), "{Enter}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(server.keys()).toEqual(["GET /policies/default"]);
  });

  it("after someone else stored a policy first, saves only once their version is loaded, and does not undo their change", async () => {
    let current = policy();
    const server = fakeServer({
      "GET /policies/default": () => ({ body: current }),
      "PUT /policies/default": (body) => {
        const sent = body as ReturnType<typeof input>;
        if (sent.version !== current.version || current.version === 3) {
          // Someone else got there first, and changed another setting.
          current = { ...policy(), version: 4, ipv6: true, updated_by: "someone-else" };
          return apiError("VERSION_CONFLICT", 409);
        }
        current = { ...current, ...sent, version: 5, updated_by: "tester" };
        return { body: current };
      },
    });
    const ue = userEvent.setup();
    renderPage(<PolicyPage />, { session: editor });
    const lease = async (hours: string) => {
      await ue.clear(screen.getByLabelText("Offline lease"));
      await ue.type(screen.getByLabelText("Offline lease"), hours);
    };
    const confirmSave = async () => {
      await ue.click(screen.getByRole("button", { name: "Save" }));
      await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Replace the policy" }));
    };
    await screen.findByLabelText("Proxy mode");
    await lease("72");
    await confirmSave();

    expect(await screen.findByRole("alert")).toHaveTextContent("Someone else changed this while you were editing. Load the latest before saving again.");
    // What was typed is still there, and cannot be sent as it is.
    expect(screen.getByLabelText("Offline lease")).toHaveValue("72");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await ue.type(screen.getByLabelText("Offline lease"), "{Enter}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    await ue.click(screen.getByRole("button", { name: "Load the latest" }));
    expect(await screen.findByText(/^Version 4, last changed by someone-else on /)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "Allow IPv6" })).toBeChecked();
    expect(screen.getByLabelText("Offline lease")).toHaveValue("24");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    await lease("72");
    await confirmSave();
    expect(await screen.findByText("The policy was replaced.")).toBeInTheDocument();
    const puts = server.calls.filter((c) => c.key === "PUT /policies/default").map((c) => c.body as ReturnType<typeof input>);
    expect(puts.map((p) => [p.version, p.ipv6, p.sync.offline_lease_hours])).toEqual([
      [3, false, 72],
      // The second save is made against their version and keeps their change.
      [4, true, 72],
    ]);
  });

  it("keeps the form and says why when storing fails for another reason", async () => {
    fakeServer({ "GET /policies/default": () => ({ body: policy() }), "PUT /policies/default": () => apiError("VALIDATION_FAILED", 400) });
    const ue = userEvent.setup();
    renderPage(<PolicyPage />, { session: editor });
    await ue.click(await screen.findByRole("switch", { name: "Allow IPv6" }));
    await ue.click(screen.getByRole("button", { name: "Save" }));
    await ue.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Replace the policy" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Some of the values are not valid.");
    expect(screen.getByRole("switch", { name: "Allow IPv6" })).toBeChecked();
    // Not a conflict: it can be tried again as it is.
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Load the latest" })).not.toBeInTheDocument();
  });

  it("is read-only for a role that may not change the policy", async () => {
    const server = fakeServer({ "GET /policies/default": () => ({ body: policy() }) });
    const ue = userEvent.setup();
    renderPage(<PolicyPage />, { session: viewer });
    await screen.findByLabelText("Proxy mode");
    for (const select of screen.getAllByRole("combobox")) expect(select).toBeDisabled();
    for (const toggle of screen.getAllByRole("switch")) expect(toggle).toBeDisabled();
    for (const box of screen.getAllByRole("textbox")) expect(box).toHaveAttribute("readonly");
    const buttons = ["Save", "Add rule", "Move down: rule 1", "Move up: rule 2", "Remove: rule 1"];
    for (const name of buttons) {
      expect(screen.getByRole("button", { name }), name).toBeDisabled();
      expect(screen.getByRole("button", { name }), name).toHaveAccessibleDescription(READ_ONLY);
    }
    await ue.type(screen.getByLabelText("Attempts"), "9{Enter}");
    expect(screen.getByLabelText("Attempts")).toHaveValue("5");
    await waitFor(() => expect(server.keys()).toEqual(["GET /policies/default"]));
  });
});
