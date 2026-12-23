import { auditActions, errors, routes, type ErrorCode, type Route } from './api.ts';
import type { Words } from './repo.ts';

export declare const data: { routes: Record<string, Route[]>; errors: ErrorCode[]; actions: { action: string; words: Words }[] };

export default {
  watch: ['../../../internal/api/openapi.yaml', '../../../internal/i18n/*.go', '../../../frontend/src/lib/refusals.ts'],
  load: () => ({ routes: routes(), errors: errors(), actions: auditActions() }),
};
