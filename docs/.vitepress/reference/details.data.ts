// The details of the routes: half a megabyte, so a chunk of its own that the page fetches when a route is opened.
import { details, type Detail, type Field } from './api.ts';

export declare const data: { routes: Record<string, Detail>; types: Record<string, Field[]> };

export default { watch: ['../../../internal/api/openapi.yaml'], load: () => details() };
