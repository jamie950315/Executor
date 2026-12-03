import type { AccessIdentity } from "./access";
import { deleteDeviceConditionally, getDevice, writeAudit } from "./db";
import type { RelayFailureCode, RelayStreamResult } from "./device-relay";
import {
  errorResponse,
  jsonResponse,
  readBoundedJSON,
  requireStateChangingRequest,
} from "./http";
import { makeEnvelope } from "./shared/wire";
import { relayHTTPResponse } from "./relay-response";
import { prepareHubOwner, finalizeHubOwner, type HubOwnerAction } from "./hub-owner";

const maximumControlBodyBytes = 16 * 1024 * 1024;

const allowedControlMethods = new Set([
  "terminal",
  "terminal_output",
  "terminal_sessions",
  "filesystem_read",
  "filesystem_write",
  "desktop_observe",
  "desktop_control",
  "desktop_live",
  "device_status",
  "device_permissions",
  "control.status",
  "control.audit",
  "control.permissions",
  "control.rotate",
  "control.kill",
  "control.resume",
  "hub.delegate",
  "hub.revoke",
]);

export function isAllowedControlMethod(method: string): boolean { return allowedControlMethods.has(method); }

interface ControlRoute {
  deviceID: string;
  action: "call" | "delete";
}

export function matchControlRoute(request: Request, url: URL): ControlRoute | null {
  const match = url.pathname.match(/^\/api\/devices\/([^/]+)(?:\/(call))?\/?$/u);
  if (match?.[1] === undefined) {
    return null;
  }
  try {
    const deviceID = decodeURIComponent(match[1]);
    if (!validText(deviceID, 256)) {
      return null;
    }
    if (request.method === "DELETE" && (match[2] === undefined || match[2] === "") && url.pathname.endsWith("/")) {
      return { deviceID, action: "delete" };
    }
    if (request.method === "POST" && match[2] === "call") {
      return { deviceID, action: "call" };
    }
    return null;
  } catch {
    return null;
  }
}

export async function handleControlRoute(
  request: Request,
  env: Env,
  access: AccessIdentity,
  route: ControlRoute,
): Promise<Response> {
  const requestError = requireStateChangingRequest(request);
  if (requestError !== null) {
    return requestError;
  }
  switch (route.action) {
    case "call":
      return handleCall(request, env, access, route.deviceID);
    case "delete":
      return handleDelete(request, env, access, route.deviceID);
  }
}

async function handleCall(
  request: Request,
  env: Env,
  access: AccessIdentity,
  deviceID: string,
): Promise<Response> {
  const device = await getDevice(env.DB, deviceID);
  if (device === null) {
    return errorResponse("device not found", 404);
  }
  let method: string;
  let argumentsValue: unknown;
  try {
    const body = await readBoundedJSON(request, maximumControlBodyBytes);
    const record = exactRecord(body, ["method", "arguments"]);
    if (!validText(record.method, 256) || !isAllowedControlMethod(record.method)) {
      throw new Error("invalid method");
    }
    method = record.method;
    argumentsValue = record.arguments;
  } catch (error) {
    const tooLarge = error instanceof Error && error.message === "request too large";
    return errorResponse(tooLarge ? "request too large" : "invalid request", tooLarge ? 413 : 400);
  }
  let hubAction: HubOwnerAction | undefined;
  if (method === "hub.delegate" || method === "hub.revoke") {
    try { hubAction = await prepareHubOwner(env.DB,method,argumentsValue); argumentsValue = hubAction.input; }
    catch { return errorResponse("registered Hub required",400); }
  }
  const requestID = crypto.randomUUID();
  const relayEnvelope = makeEnvelope("request", crypto.randomUUID(), {
    request_id: requestID,
    method,
    arguments: {
      authorization: {
        access_subject: access.subject,
      },
      input: argumentsValue,
    },
  });
  const relayed: RelayStreamResult = await env.DEVICE_RELAY.getByName(deviceID).relayStream(relayEnvelope);
  if (!relayed.ok) {
    await writeAudit(env.DB, deviceID, access.subject, method, relayed.error, Date.now());
    return relayErrorResponse(relayed.error);
  }
  let response = await relayHTTPResponse(relayed.stream, requestID, request.signal);
  if (hubAction !== undefined) response = await finalizeHubOwner(request,response,env,device,hubAction,requestID);
  try {
    await writeAudit(env.DB, deviceID, access.subject, method, response.ok ? "forwarded" : "response_failed", Date.now());
  } catch {
    // The device may already have executed the operation. Preserve its response.
    console.error("executor_relay_audit", { request_id: requestID, code: "audit_write_failed" });
  }
  return response;
}

async function handleDelete(
  request: Request,
  env: Env,
  access: AccessIdentity,
  deviceID: string,
): Promise<Response> {
  const device = await getDevice(env.DB, deviceID);
  if (device === null) {
    return errorResponse("device not found", 404);
  }
  try {
    exactRecord(await readBoundedJSON(request, 1024), []);
  } catch {
    return errorResponse("invalid request", 400);
  }
  const deleted = await deleteDeviceConditionally(env.DB, device, Date.now());
  if (!deleted.deleted) {
    await writeAudit(env.DB, deviceID, access.subject, "device.delete", "changed", Date.now());
    return errorResponse("device changed", 409);
  }
  await disconnectDeletedDevice(env.DEVICE_RELAY.getByName(deviceID), device.generation);
  await writeAudit(env.DB, deviceID, access.subject, "device.delete", "success", Date.now());
  return jsonResponse({ deleted: true });
}

export async function disconnectDeletedDevice(
  relay: { disconnect(generation: number): Promise<void> },
  generation: number,
): Promise<void> {
  try {
    await relay.disconnect(generation);
  } catch {
    // The registry deletion is authoritative. A temporary Durable Object
    // failure must not turn that completed deletion into an ambiguous 500.
    console.error("deleted device relay disconnect failed");
  }
}

function relayErrorResponse(error: RelayFailureCode): Response {
  switch (error) {
    case "offline":
      return errorResponse("device offline", 503);
    case "message_too_large":
      return errorResponse("request too large", 413);
    case "duplicate":
    case "timeout":
    case "protocol":
      return errorResponse("relay unavailable", 503);
  }
}

function exactRecord(value: unknown, keys: readonly string[]): Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new Error("invalid request");
  }
  const record = value as Record<string, unknown>;
  if (Object.keys(record).length !== keys.length || !keys.every((key) => Object.hasOwn(record, key))) {
    throw new Error("invalid request");
  }
  return record;
}

function validText(value: unknown, maximum: number): value is string {
  return typeof value === "string" && value.trim().length > 0 && value.length <= maximum;
}
