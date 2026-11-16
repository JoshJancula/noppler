/** Structured error payload for the universal error modal. */
export interface AppErrorPayload {
  message: string;
  context?: string;
  operation?: string;
  tab?: string;
  timestamp: string;
  platform?: string;
  locale?: string;
  userAgent?: string;
  details?: Record<string, unknown>;
  cause?: string;
}

export function appErrorFromUnknown(
  error: unknown,
  extras: Partial<AppErrorPayload> = {},
): AppErrorPayload {
  const message =
    error instanceof Error
      ? error.message
      : typeof error === "string"
        ? error
        : String(error);

  const cause =
    error instanceof Error && error.stack ? error.stack : undefined;

  return {
    message: message || "Something went wrong",
    timestamp: new Date().toISOString(),
    cause,
    ...extras,
  };
}
