// The contract, read from the same file the server and the console are
// built against, and a validator of responses against it.
import Ajv2020 from "ajv/dist/2020.js";
import addFormats from "ajv-formats";
import { readFileSync } from "node:fs";
import { parse } from "yaml";

const METHODS = ["get", "post", "put", "patch", "delete"];

export function loadContract(file = process.env.E2E_CONTRACT) {
  const doc = parse(readFileSync(file, "utf8"));
  const deref = (node) => (node && node.$ref ? doc.components[node.$ref.split("/")[2]][node.$ref.split("/")[3]] : node);

  const operations = [];
  for (const [path, item] of Object.entries(doc.paths)) {
    for (const method of METHODS) {
      const op = item[method];
      if (!op) continue;
      const responses = {};
      for (const [status, response] of Object.entries(op.responses)) {
        const content = deref(response).content ?? {};
        responses[status] = { json: content["application/json"]?.schema, types: Object.keys(content) };
      }
      const body = deref(op.requestBody);
      operations.push({
        id: op.operationId,
        method: method.toUpperCase(),
        path,
        permission: op["x-permission"],
        reauth: op["x-requires-reauth"] === true,
        // "session" unless the operation says otherwise: none at all, or the pre-authentication cookie.
        security: op.security === undefined ? "session" : op.security.length === 0 ? "none" : Object.keys(op.security[0])[0],
        hasBody: Boolean(body),
        bodyRequired: Boolean(body?.required),
        pathParams: [...path.matchAll(/\{(\w+)\}/g)].map((m) => m[1]),
        responses,
      });
    }
  }

  const ajv = new Ajv2020({ strict: false, allErrors: true });
  addFormats(ajv);
  // Schemas are registered under the URI their references use.
  const schemas = doc.components.schemas;
  ajv.addSchema({ $id: "contract", components: { schemas } });
  const compiled = new Map();
  const validator = (schema) => {
    const key = JSON.stringify(schema);
    if (!compiled.has(key)) compiled.set(key, ajv.compile(JSON.parse(key.replaceAll('"#/components/', '"contract#/components/'))));
    return compiled.get(key);
  };

  /** What is wrong with a response for an operation, or null when it is as the contract says. */
  function mismatch(operation, status, body, type = "application/json") {
    // `default` stands only for server errors; any other status must be declared on its own.
    const declared = operation.responses[String(status)] ?? (status >= 500 ? operation.responses.default : undefined);
    if (!declared) return `status ${status} is not among the contract's responses (${Object.keys(operation.responses).join(", ")})`;
    if (declared.types.length === 0) return body === undefined ? null : "the contract declares no body for this response";
    if (!declared.json) return declared.types.some((t) => type.includes(t)) ? null : `content type ${type}, the contract says ${declared.types.join(", ")}`;
    if (!type.includes("application/json")) return `content type ${type}, the contract says application/json`;
    const validate = validator(declared.json);
    return validate(body) ? null : ajv.errorsText(validate.errors, { dataVar: "body" });
  }

  return {
    doc,
    operations,
    byId: new Map(operations.map((o) => [o.id, o])),
    // The client contract has no permission table: its owner is always the token's user.
    roles: doc["x-permissions"]?.roles ?? [],
    grants: doc["x-permissions"]?.grants ?? {},
    errorCodes: doc.components.schemas.ErrorCode.enum,
    mismatch,
  };
}

/** The path of an operation with its parameters filled in. */
export function pathOf(operation, params = {}) {
  return operation.path.replace(/\{(\w+)\}/g, (_, name) => {
    if (params[name] === undefined) throw new Error(`${operation.id}: no value for {${name}}`);
    return encodeURIComponent(params[name]);
  });
}
