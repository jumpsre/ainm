// What the accounts step prepared: the servers and the signed-in admins.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { Client } from "./client.mjs";

export const state = JSON.parse(readFileSync(process.env.E2E_STATE, "utf8"));

/** A client that continues the session of the admin holding `role`. */
export const clientFor = (role) => new Client(state.api, state.roles[role]);

/**
 * Runs SQL in the test database. Used only for what M1 has no API for:
 * a device, which in later milestones the desktop client registers.
 */
export function sql(statement) {
  return execFileSync(process.env.E2E_DOCKER, ["exec", process.env.E2E_DB_CONTAINER, "psql", "-h", "127.0.0.1", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-Atc", statement], { encoding: "utf8" }).trim();
}
