# Beacon workspace

The React workspace owns the browser routes and calls Beacon's REST API (`/api/v1`) with the
signed-in session's cookie, sending the session's CSRF secret (from `GET /api/v1/me`) in
`X-CSRF-Token` on every write. The API sends no bearer credential to the browser. The browser
terminal and live sessions are the API's WebSockets (`/api/v1/machines/{name}/terminal`,
`/api/v1/sessions/{id}/live`).

## Layout

- `src/areas/<area>/index.tsx` (monitoring, access, vault, platform): each area's routes,
  redirects, navigation items and command palette providers (`Area` in `src/lib/router.tsx`).
  `src/areas/index.ts` lists them; the sidebar's groups and their order are in `src/shell.tsx`.
- `src/lib/`: `api.ts` (`api.get/post/put/patch/del`, `ApiError`, `useResource`), `i18n.tsx`
  (`t()`, `msg()`, formatters), `router.tsx`, `session.tsx` (`useMe`, `useCan`).
- `src/ui/`: the shared components (DataTable, Dialog, Modal and useConfirm, Tree, Tag, Toasts,
  EmptyState, StatCard, HeartbeatBar, Chart, Terminal, CommandPalette), exported from
  `src/ui/index.ts`. `src/areas/platform/groups.tsx` is the worked example of a page.
- Styles: the shared ones in `src/styles/` (`tokens.css`, with the rules of the look at its head,
  `base.css`, `controls.css`, `frame.css`, `parts.css`, `table.css`, `overlay.css`,
  `terminal.css`, `motion.css`); each area's own in `src/access.css`, `src/monitoring.css`,
  `src/vault.css`, `src/platform.css` and `src/overview.css`. `src/main.tsx` imports them in this
  order. A property of a part is set in one place: change it there, do not lay a rule over it.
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
tree before GoReleaser compiles `beacon`. The image packages that binary, and every `/console`
address opens the React console's page of that name. The frontend, the API and the public pages share
one process and origin. Signed share links to an alert or a session keep their server-rendered views.
A Go development build without the embedded assets still serves the JSON API for Vite.
