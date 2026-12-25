import { HttpErrorResponse } from '@angular/common/http';
import { TimeoutError } from 'rxjs';

export type ProblemCode =
  | 'VALIDATION_ERROR'
  | 'NOT_FOUND'
  | 'IDEMPOTENCY_KEY_REUSED'
  | 'INTERNAL'
  | 'PAYLOAD_TOO_LARGE'
  | 'NETWORK'
  | 'TIMEOUT'
  | 'UNKNOWN';

export interface ApiProblem {
  code: ProblemCode;
  /** User-facing message, owned by the client (does not echo the server text verbatim). */
  message: string;
  /** Per-field errors taken from the server's error.details. */
  fieldErrors: Record<string, string>;
}

const SERVER_CODES: readonly ProblemCode[] = [
  'VALIDATION_ERROR',
  'NOT_FOUND',
  'IDEMPOTENCY_KEY_REUSED',
  'INTERNAL',
];

const MESSAGES: Record<ProblemCode, string> = {
  VALIDATION_ERROR: 'The server rejected the request. Please check your input.',
  NOT_FOUND: 'The requested order does not exist.',
  IDEMPOTENCY_KEY_REUSED:
    'This submission key was already used with different content. A new key will be used on the next attempt.',
  INTERNAL: 'The server hit an unexpected error. Please try again shortly.',
  PAYLOAD_TOO_LARGE: 'The request is too large for the server.',
  NETWORK: 'Cannot reach the server. Check your connection and try again.',
  TIMEOUT: 'The server took too long to respond. Try again; the same order will not be duplicated.',
  UNKNOWN: 'Something went wrong. Please try again.',
};

export function toApiProblem(err: unknown): ApiProblem {
  if (err instanceof TimeoutError) return problem('TIMEOUT');
  if (!(err instanceof HttpErrorResponse)) return problem('UNKNOWN');
  if (err.status === 0) return problem('NETWORK');
  if (err.status === 413) return problem('PAYLOAD_TOO_LARGE');

  const body = readErrorBody(err.error);
  const code = SERVER_CODES.find((c) => c === body?.code);
  if (code) return problem(code, readFieldErrors(body?.details));
  if (err.status === 404) return problem('NOT_FOUND');
  if (err.status >= 500) return problem('INTERNAL');
  return problem('UNKNOWN');
}

function problem(code: ProblemCode, fieldErrors: Record<string, string> = {}): ApiProblem {
  const message =
    code === 'VALIDATION_ERROR' && Object.keys(fieldErrors).length > 0
      ? 'Please fix the highlighted fields.'
      : MESSAGES[code];
  return { code, message, fieldErrors };
}

function readErrorBody(raw: unknown): { code?: unknown; details?: unknown } | null {
  if (typeof raw !== 'object' || raw === null) return null;
  const inner = (raw as { error?: unknown }).error;
  return typeof inner === 'object' && inner !== null ? inner : null;
}

// Only a string -> string map is accepted; any other value is dropped so the template never renders unexpected data.
function readFieldErrors(details: unknown): Record<string, string> {
  if (typeof details !== 'object' || details === null) return {};
  const out: Record<string, string> = {};
  for (const [field, msg] of Object.entries(details)) {
    if (typeof msg === 'string') out[field] = msg;
  }
  return out;
}
