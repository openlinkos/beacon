import { commands } from './cli.ts';

export declare const data: ReturnType<typeof commands>;

export default { watch: ['../../../cmd/beacon/*.go'], load: () => commands() };
