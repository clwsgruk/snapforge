import type { ActionEvent } from "@monitor/lib/dashboard-types";
import { isJsonObject, isString, type JsonValue } from "@monitor/lib/json";

export const isActionEvent = (value: JsonValue | undefined): value is ActionEvent =>
  isJsonObject(value) &&
  isString(value.id) &&
  value.id !== "" &&
  isString(value.execution_id) &&
  value.execution_id !== "" &&
  isString(value.action) &&
  value.action !== "" &&
  isString(value.occurred_at) &&
  value.occurred_at !== "" &&
  (value.actor_type === "snapforge" || value.actor_type === "operator") &&
  isString(value.actor_identity) &&
  value.actor_identity !== "" &&
  (value.repository === undefined || isString(value.repository)) &&
  (value.external_url === undefined || isString(value.external_url)) &&
  (value.external_label === undefined || isString(value.external_label));
