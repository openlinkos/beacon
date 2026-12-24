import { tools } from './mcp.ts';

export declare const data: ReturnType<typeof tools>;

export default { watch: ['./mcp.json', '../../../frontend/src/areas/platform/connect.tsx'], load: () => tools() };
