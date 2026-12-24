// How Beacon is installed, said once: the first screen and the last section both show it.
export const install = `curl -fsSLO https://beacon.openlinkos.com/compose.yaml
docker compose up -d`;

/** The command that connects an agent, with the address of the reader's own Beacon in place of the example. */
export const connect = 'claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp';

export const repository = 'https://github.com/openlinkos/beacon';
