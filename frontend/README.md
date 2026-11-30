# Beacon workspace

The React workspace owns the browser routes and calls Beacon's REST API (`/api/v1`) with the
signed-in session's cookie, sending the session's CSRF secret (from `GET /api/v1/me`) in
`X-CSRF-Token` on every write. The API sends no bearer credential to the browser. Older pages
still read the same-origin `/console/api/v1` interface until their area moves them.

## Layout

- `src/areas/<area>/index.tsx` (monitoring, access, vault, platform): each area's routes,
  redirects, navigation items and command palette providers (`Area` in `src/lib/router.tsx`).
  `src/areas/index.ts` lists them; the sidebar's groups and their order are in `src/shell.tsx`.
- `src/lib/`: `api.ts` (`api.get/post/put/patch/del`, `ApiError`, `useResource`), `i18n.tsx`
  (`t()`, `msg()`, formatters), `router.tsx`, `session.tsx` (`useMe`, `useCan`).
- `src/ui/`: the shared components (DataTable, Drawer, Modal and useConfirm, Tree, Tag, Toasts,
  EmptyState, StatCard, HeartbeatBar, Chart, Terminal, CommandPalette), exported from
  `src/ui/index.ts`. `src/areas/platform/groups.tsx` is the worked example of a page.
- Styles: tokens and shared components in `src/styles.css`; each area's own in
  `src/monitoring.css`, `src/access.css`, `src/vault.css` and `src/platform.css`.
- Text is English passed to `t('…')` (or marked `msg('…')`), with `{name}` placeholders; the
  Chinese goes in the area's part of `internal/i18n/zh_*.go`, which `TestCatalogue` checks.

## Local development

Start a local Beacon server, then run:

```sh
pnpm --dir frontend install --frozen-lockfile
BEACON_API_ORIGIN=http://127.0.0.1:17001 pnpm --dir frontend dev
```

Open `http://localhost:5173/workspace/`. Vite proxies sign-in, API requests and the static
replay assets. Use HTTPS for browsers that require it for secure localhost cookies. Use
the supported Node version from `package.json`.

## Packaging

From the repository root:

```sh
sh scripts/build-workspace.sh
go build ./cmd/beacon
```

The release hook builds the frontend and copies only its static output into the Go embed
tree before GoReleaser compiles `beacon`. The image packages that binary and `/console`
opens the React console by default. The frontend, session API and public status pages share
one process and origin. Existing signed detail URLs keep their server-rendered views.
A Go development build without the embedded assets still serves the JSON API for Vite.
