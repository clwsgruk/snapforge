export type JsonObject = { [key: string]: JsonValue | undefined };
export type JsonValue = null | boolean | number | string | JsonValue[] | JsonObject;

export const isJsonObject = (value: JsonValue | undefined): value is JsonObject =>
  typeof value === "object" && value !== null && !Array.isArray(value);

export const isString = (value: unknown): value is string => typeof value === "string";
export const isNumber = (value: unknown): value is number => typeof value === "number";
export const isBoolean = (value: unknown): value is boolean => typeof value === "boolean";

export const responseError = (body: JsonValue, fallback: string): string =>
  isJsonObject(body) && isString(body.error) ? body.error : fallback;
